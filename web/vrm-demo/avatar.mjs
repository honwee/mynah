import * as THREE from "three";
import { GLTFLoader } from "three/addons/loaders/GLTFLoader.js";
import { VRMLoaderPlugin, VRMUtils } from "@pixiv/three-vrm";
import { placeholder } from "./placeholder.mjs";
import { vowels } from "./visemes.mjs";

// three-vrm normalizes VRM 0.x presets to 1.0 names. For plain glTF,
// collect every matching primitive once, including split face materials.
function bindings(root, expressions) {
  const aliases = { a: "aa", i: "ih", u: "ou", e: "ee", o: "oh", mouthopen: "jawopen" };
  const presets = new Map();
  for (const key of [...vowels, "blink", "blinkLeft", "blinkRight", "jawOpen"]) {
    if (expressions?.getExpression(key)?.binds.length) {
      presets.set(key.toLowerCase(), [value => expressions.setValue(key, value)]);
    }
  }
  const setters = new Map(presets);
  root.traverse(mesh => {
    for (const [name, index] of Object.entries(mesh.morphTargetDictionary ?? {})) {
      const short = name.toLowerCase().replace(/^(fcl_mth_|viseme_)/, "");
      const key = aliases[short] ?? short;
      if (presets.has(key)) continue;
      if (!setters.has(key)) setters.set(key, []);
      setters.get(key).push(value => { mesh.morphTargetInfluences[index] = value; });
    }
  });
  const set = (key, value) => setters.get(key)?.forEach(apply => apply(value));
  const available = vowels.filter(key => setters.has(key));
  const missing = vowels.filter(key => !setters.has(key));
  const fallback = setters.has("jawopen") ? "jawopen" : available[0];
  function apply(weights, blink) {
    for (const key of available) set(key, weights[key]);
    if (fallback && missing.length) {
      const extra = missing.reduce((sum, key) => sum + weights[key], 0);
      set(fallback, (weights[fallback] ?? 0) + extra);
    }
    if (setters.has("blink")) set("blink", blink);
    else {
      set("blinkleft", blink);
      set("blinkright", blink);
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
  if (vrm) {
    VRMUtils.rotateVRM0(vrm);
    // VRM 0 and 1 have opposite local X axes, even after rotating the scene.
    const drop = vrm.meta.metaVersion === "0" ? -1.25 : 1.25;
    vrm.humanoid.getNormalizedBoneNode("leftUpperArm").rotation.z = -drop;
    vrm.humanoid.getNormalizedBoneNode("rightUpperArm").rotation.z = drop;
    vrm.update(0);
  }
  root.updateMatrixWorld(true);
  const box = new THREE.Box3().setFromObject(root);
  const size = box.getSize(new THREE.Vector3());
  if (!size.y || !Number.isFinite(size.y)) {
    VRMUtils.deepDispose(root);
    throw new Error("Empty model");
  }
  const face = bindings(root, vrm?.expressionManager);
  const head = vrm?.humanoid.getNormalizedBoneNode("head");
  const origin = box.getCenter(new THREE.Vector3());
  // Frame VRM as a bust. Without a humanoid rig keep the whole asset in view.
  if (head) origin.y = box.max.y - 0.21 * size.y;
  const baseY = root.position.y;
  function pose(weights, blink, time, dt) {
    root.position.y = baseY + 0.003 * size.y * Math.sin(time * 2);
    if (head) head.rotation.set(0.02 * Math.sin(time), 0.08 * Math.sin(time * 0.77), 0);
    face.apply(weights, blink);
    vrm?.update(dt);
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
    render(weights, time, dt) {
      const blink = Math.max(0, 1 - Math.abs(time % 3.7 - 2.4) / 0.11);
      avatar.pose(weights, blink, time, Math.min(dt, 0.1));
      renderer.render(scene, camera);
      return avatar.hasMouth;
    },
  };
}
