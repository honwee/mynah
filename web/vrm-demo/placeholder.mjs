import * as THREE from "three";
import { RoundedBoxGeometry } from "three/addons/geometries/RoundedBoxGeometry.js";

// A small desktop robot made entirely of primitives. The display is its face.
export function placeholder() {
  const root = new THREE.Group();
  // Pivot the whole bust at the chest, keeping the original part coordinates.
  const body = new THREE.Group();
  body.position.y = 1.65;
  root.add(body);
  const head = new THREE.Group();
  body.add(head);
  const shell = new THREE.MeshPhongMaterial({ color: 0xf5f6ff, shininess: 45 });
  const trim = new THREE.MeshPhongMaterial({ color: 0x313348 });
  const glass = new THREE.MeshPhongMaterial({ color: 0x121224, shininess: 65, specular: 0x333343 });
  const led = new THREE.MeshBasicMaterial({ color: 0xc0ff84 });
  const blush = new THREE.MeshBasicMaterial({ color: 0xac9cfb });
  const baseBlush = blush.color.clone();
  const lime = new THREE.MeshPhongMaterial({ color: 0xafff63, emissive: 0x324d11 });
  function part(parent, geometry, material, x, y, z) {
    const mesh = new THREE.Mesh(geometry, material);
    mesh.position.set(x, y, z);
    parent.add(mesh);
    return mesh;
  }
  const box = (x, y, z, radius) => new RoundedBoxGeometry(x, y, z, 5, radius);
  const ball = new THREE.SphereGeometry(1, 28, 18);

  part(head, box(2.18, 1.72, 1.5, 0.67), shell, 0, 0, 0);
  part(head, box(1.96, 1.44, 1.13, 0.54), glass, 0, -0.01, 0.28);
  part(head, new THREE.CapsuleGeometry(0.038, 0.35), trim, 0, 0.98, 0);
  part(head, ball, lime, 0, 1.18, 0).scale.setScalar(0.14);

  const eyes = [], arms = [];
  for (const side of [-1, 1]) {
    part(head, ball, trim, side * 1.05, 0, 0).scale.set(0.2, 0.42, 0.4);
    part(head, ball, shell, side * 1.15, 0, 0).scale.set(0.21, 0.38, 0.36);
    part(head, ball, lime, side * 1.29, 0, 0).scale.set(0.09, 0.23, 0.23);
    const eye = part(head, new THREE.CapsuleGeometry(0.085, 0.164, 8, 20), led, side * 0.4, 0.063, 0.83);
    eyes.push({ eye, side });
    for (const x of [0.49, 0.57]) {
      part(head, new THREE.CapsuleGeometry(0.021, 0.06), blush, side * x, -0.139, 0.843).rotation.z = -0.42;
    }
    const shoulder = new THREE.Group();
    shoulder.position.set(side * 0.77, -1.29, 0);
    body.add(shoulder);
    part(shoulder, ball, trim, 0, 0, 0).scale.set(0.29, 0.34, 0.29);
    part(shoulder, box(0.57, 1.09, 0.68, 0.28), shell, side * 0.2, -0.28, 0).rotation.z = side * 0.3;
    arms.push({ shoulder, side });
  }

  part(body, new THREE.CylinderGeometry(0.39, 0.44, 0.68, 40), trim, 0, -0.73, 0);
  part(body, new THREE.CylinderGeometry(0.43, 0.43, 0.055, 40), lime, 0, -0.775, 0);
  part(body, box(1.55, 1.55, 1.18, 0.53), shell, 0, -1.65, 0);
  for (const [i, height] of [0.04, 0.15, 0.28, 0.15, 0.04].entries()) {
    part(body, new THREE.CapsuleGeometry(0.031, height), trim, (i - 2) * 0.105, -1.44, 0.59);
  }

  const mouth = part(head, ball.clone(), led, 0, -0.27, 0.85);
  const positions = mouth.geometry.attributes.position;
  const original = ball.attributes.position;
  function pose({ aa, ih, ou, ee, oh, closed }, motion) {
    const { breath, pitch, yaw, roll, torsoYaw, torsoRoll, blink, gazeX, gazeY, happy, relaxed } = motion;
    root.position.y = -1.65 + 0.018 * breath;
    root.rotation.set(-0.01 * breath, torsoYaw, torsoRoll);
    head.position.y = 0.33 + 0.008 * breath;
    head.rotation.set(pitch, yaw, roll);
    for (const { shoulder, side } of arms) {
      shoulder.position.y = -1.29 + 0.014 * breath;
      shoulder.rotation.z = side * (side > 0 ? motion.leftArm : motion.rightArm);
    }
    // Pip smiles with its eyes and cheek lights, leaving the mouth to audio.
    for (const { eye, side } of eyes) {
      eye.position.set(side * 0.4 + 0.048 * gazeX, 0.063 + 0.025 * gazeY, 0.83);
      eye.scale.y = (1 - 0.94 * blink) * (1 - relaxed);
      eye.rotation.z = -side * happy;
    }
    blush.color.copy(baseBlush).lerp(led.color, 2 * happy);
    mouth.scale.set(0.2 + 0.09 * ee + 0.05 * ih - 0.1 * ou - 0.05 * oh, 1, 0.028);
    const height = 0.022 + 0.18 * aa + 0.07 * ih + 0.105 * ou + 0.1 * ee + 0.155 * oh;
    for (let i = 0; i < positions.count; i++) {
      const curve = original.getX(i) ** 2 * (0.068 * closed + 0.04 * ee);
      positions.setY(i, original.getY(i) * height + curve);
    }
    positions.needsUpdate = true;
  }
  return { root, pose, width: 3.35, height: 3.85, hasMouth: true };
}
