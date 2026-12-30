import * as THREE from "three";
import { GLTFLoader } from "three/addons/loaders/GLTFLoader.js";
import { VRMLoaderPlugin, VRMUtils } from "@pixiv/three-vrm";
import { placeholder } from "./placeholder.mjs";
import { motionAt, speechLevel } from "./timing.mjs";
import { vowels } from "./visemes.mjs";

// Even a tiny expression weight can block the entire mouth or blink group.
// Also exclude presets that add weight to the same mesh and morph index.
function conflicts(binds, protectedBinds) {
  return binds.some(bind => bind.primitives && protectedBinds.some(other =>
    other.index === bind.index && bind.primitives.some(mesh => other.primitives?.includes(mesh))));
}

// three-vrm normalizes VRM 0.x presets to 1.0 names. For plain glTF,
// collect every matching primitive once, including split face materials.
function bindings(root, vrm) {
  const expressions = vrm?.expressionManager;
  const aliases = { a: "aa", i: "ih", u: "ou", e: "ee", o: "oh", mouthopen: "jawopen" };
  const mouth = [...vowels, "jawOpen"];
  const lids = ["blink", "blinkLeft", "blinkRight"];
  const names = new Map([...mouth, ...lids].map(key => [key.toLowerCase(), key]));
  const raw = new Map();
  root.traverse(mesh => {
    for (const [name, index] of Object.entries(mesh.morphTargetDictionary ?? {})) {
      const short = name.toLowerCase().replace(/^(fcl_mth_|viseme_)/, "");
      const key = names.get(aliases[short] ?? short);
      if (!key) continue;
      if (!raw.has(key)) raw.set(key, []);
      raw.get(key).push({ primitives: [mesh], index });
    }
  });

  // Resolve in priority order, including models that mix presets and named
  // morphs. A preset takes precedence over a raw target with the same name.
  const presets = new Set();
  function resolve(keys, reserved) {
    const used = [];
    for (const key of keys) {
      const preset = expressions?.getExpression(key);
      if (preset?.binds.length) {
        raw.delete(key);
        if (reserved && (preset.overrideMouth !== "none" || conflicts(preset.binds, reserved))) continue;
        presets.add(key);
        used.push(...preset.binds);
      } else if (raw.has(key)) {
        if (reserved && conflicts(raw.get(key), reserved)) raw.delete(key);
        else used.push(...raw.get(key));
      }
    }
    return used;
  }
  const mouthBinds = resolve(mouth);
  const protectedBinds = mouthBinds.concat(resolve(lids, mouthBinds));
  for (const key of ["happy", "relaxed"]) {
    const preset = expressions?.getExpression(key);
    if (!preset?.binds.length || preset.isBinary) continue;
    if (preset.overrideMouth !== "none" || preset.overrideBlink !== "none") continue;
    if (!conflicts(preset.binds, protectedBinds)) presets.add(key);
  }
  const has = key => presets.has(key) || raw.has(key);
  const available = vowels.filter(has);
  const missing = vowels.filter(key => !has(key));
  const fallback = has("jawOpen") ? "jawOpen" : available[0];
  const blinkKeys = has("blink") ? ["blink"] : ["blinkLeft", "blinkRight"];
  function apply(weights, motion, dt) {
    const values = { ...weights, happy: motion.happy, relaxed: motion.relaxed };
    if (fallback && missing.length) {
      values[fallback] = missing.reduce((sum, key) => sum + weights[key], weights[fallback] ?? 0);
    }
    for (const key of blinkKeys) values[key] = motion.blink;
    for (const key of presets) {
      if (key in values) expressions.setValue(key, values[key]);
    }
    // three-vrm clears all managed morphs, even for an inactive expression
    // sharing a raw vowel target. Apply the raw fallbacks last.
    vrm?.update(dt);
    for (const [key, binds] of raw) {
      if (!(key in values)) continue;
      for (const { primitives, index } of binds) primitives[0].morphTargetInfluences[index] = values[key];
    }
  }
  const label = available.length ? available.length + "/5 vowels" : fallback ? "Jaw only" : "No mouth targets";
  return { apply, label, hasMouth: !!fallback };
}

async function loadModel(file) {
  const manager = new THREE.LoadingManager();
  let external = false;
  manager.setURLModifier(url => {
    if (/^(data|blob):/i.test(url)) return url;
    external = true;
    throw new Error("Only embedded buffers and textures are supported.");
  });
  const loader = new GLTFLoader(manager);
  loader.register(parser => new VRMLoaderPlugin(parser));
  const gltf = await loader.parseAsync(await file.arrayBuffer(), "");
  const vrm = gltf.userData.vrm;
  const root = gltf.scene;
  // GLTFLoader may tolerate a missing texture and resolve anyway.
  if (external) {
    VRMUtils.deepDispose(root);
    throw new Error("External texture");
  }
  if (vrm) VRMUtils.rotateVRM0(vrm);
  const bone = name => vrm?.humanoid.getNormalizedBoneNode(name);
  const head = bone("head");
  const torso = bone("upperChest") ?? bone("chest") ?? bone("spine");
  const eyes = [bone("leftEye"), bone("rightEye")].filter(Boolean);
  // VRM 0 and 1 have opposite local X and Z axes, even after rotating the scene.
  const facing = vrm?.meta.metaVersion === "0" ? -1 : 1;
  const arms = ["left", "right"].map(side => {
    const sign = side === "left" ? facing : -facing;
    const arm = bone(side + "UpperArm");
    const shoulder = bone(side + "Shoulder");
    // Frame the model with the original arm drop. Always gesture from this
    // baseline so silence and disabling motion restore the same pose.
    const drop = -1.25 * sign;
    if (arm) arm.rotation.z = drop;
    return { arm, shoulder, sign, drop, key: side + "Arm" };
  });
  vrm?.update(0);
  root.updateMatrixWorld(true);
  const box = new THREE.Box3().setFromObject(root);
  const size = box.getSize(new THREE.Vector3());
  if (!size.y || !Number.isFinite(size.y)) {
    VRMUtils.deepDispose(root);
    throw new Error("Empty model");
  }
  const face = bindings(root, vrm);
  const origin = box.getCenter(new THREE.Vector3());
  // Frame VRM as a bust. Without a humanoid rig keep the whole asset in view.
  if (head) origin.y = box.max.y - 0.21 * size.y;
  const baseY = root.position.y;
  function pose(weights, motion, dt) {
    const { breath, pitch, yaw, roll, torsoYaw, torsoRoll, gazeX, gazeY } = motion;
    root.position.y = baseY + 0.0025 * size.y * breath;
    if (torso) torso.rotation.set(-facing * 0.01 * breath, torsoYaw, facing * torsoRoll);
    if (head) head.rotation.set(facing * pitch, yaw, facing * roll);
    for (const eye of eyes) eye.rotation.set(-facing * 0.025 * gazeY, 0.05 * gazeX, 0);
    for (const { arm, shoulder, sign, drop, key } of arms) {
      if (shoulder) shoulder.rotation.z = sign * 0.018 * breath;
      if (arm) arm.rotation.z = drop + sign * motion[key];
    }
    face.apply(weights, motion, dt);
  }
  return {
    root, pose, origin, hasMouth: face.hasMouth,
    label: (vrm ? "VRM " + vrm.meta.metaVersion : "glTF") + " · " + face.label,
    height: size.y * (head ? 0.55 : 1.2),
    width: head ? size.y * 0.45 : size.x * 1.2,
    depth: size.z,
  };
}

export function createStage(canvas, lowResolution = false) {
  const renderer = new THREE.WebGLRenderer({ canvas, alpha: true, antialias: !lowResolution });
  renderer.setPixelRatio(Math.min(devicePixelRatio, lowResolution ? 0.7 : 2));
  const scene = new THREE.Scene();
  const camera = new THREE.PerspectiveCamera(26);
  scene.add(new THREE.HemisphereLight(0xffffff, 0xb1a3db, 1.55));
  const key = new THREE.DirectionalLight(0xfff8ec, 2.1);
  key.position.set(-4, 6, 4);
  const rim = new THREE.DirectionalLight(0xe4eaff, 2.8);
  rim.position.set(4, 3, -3);
  scene.add(key, rim);

  let avatar = placeholder();
  let speech = 0;
  scene.add(avatar.root);
  function resize() {
    const { clientWidth: w, clientHeight: h } = canvas;
    renderer.setSize(w, h, false);
    camera.aspect = w / h;
    const height = Math.max(avatar.height, avatar.width / camera.aspect);
    const distance = height / (2 * Math.tan(THREE.MathUtils.degToRad(camera.fov / 2)));
    camera.position.copy(avatar.origin ?? new THREE.Vector3());
    camera.position.z += distance + (avatar.depth ?? 0) / 2;
    camera.near = distance / 100;
    camera.far = distance * 3 + (avatar.depth ?? 0);
    camera.updateProjectionMatrix();
  }
  new ResizeObserver(resize).observe(canvas);
  resize();

  return {
    async load(file) {
      const next = file ? await loadModel(file) : placeholder();
      scene.remove(avatar.root);
      VRMUtils.deepDispose(avatar.root);
      avatar = next;
      scene.add(avatar.root);
      resize();
      return avatar.label;
    },
    render(weights, time, dt, rms = 0, enabled = true) {
      speech = speechLevel(speech, rms, dt);
      avatar.pose(weights, motionAt(time, speech, { enabled }), Math.min(dt, 0.1));
      renderer.render(scene, camera);
      return avatar.hasMouth;
    },
  };
}
