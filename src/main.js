import * as THREE from "three";
import { OrbitControls } from "three/examples/jsm/controls/OrbitControls.js";
import { EffectComposer } from "three/examples/jsm/postprocessing/EffectComposer.js";
import { RenderPass } from "three/examples/jsm/postprocessing/RenderPass.js";
import { ShaderPass } from "three/examples/jsm/postprocessing/ShaderPass.js";
import "./style.css";

const canvas = document.querySelector("#world");
const cursorRing = document.querySelector("#cursorRing");
const toolButtons = [...document.querySelectorAll("[data-tool]")];
const undoButton = document.querySelector("#undoButton");
const resetCameraButton = document.querySelector("#resetCameraButton");
const newGladeButton = document.querySelector("#newGladeButton");
const exportButton = document.querySelector("#exportButton");
const soundButton = document.querySelector("#soundButton");
const timeButton = document.querySelector("#timeButton");
const timeSwitch = document.querySelector("#timeSwitch");
const timeName = document.querySelector("#timeName");
const seasonLabel = document.querySelector("#seasonLabel");
const spacingSlider = document.querySelector("#spacingSlider");
const spacingValue = document.querySelector("#spacingValue");
const toast = document.querySelector("#toast");

const scene = new THREE.Scene();
scene.background = new THREE.Color("#dce4d6");
scene.fog = new THREE.FogExp2("#dce4d6", 0.022);

const renderer = new THREE.WebGLRenderer({
  canvas,
  antialias: true,
  preserveDrawingBuffer: true,
  powerPreference: "high-performance",
});
renderer.setPixelRatio(Math.min(window.devicePixelRatio, 1.75));
renderer.setSize(window.innerWidth, window.innerHeight);
renderer.shadowMap.enabled = true;
renderer.shadowMap.type = THREE.PCFSoftShadowMap;
renderer.outputColorSpace = THREE.SRGBColorSpace;
renderer.toneMapping = THREE.ACESFilmicToneMapping;
renderer.toneMappingExposure = 1.05;

const viewSize = 18;
const camera = new THREE.OrthographicCamera();
camera.position.set(13, 14, 17);
camera.near = 0.1;
camera.far = 100;

const controls = new OrbitControls(camera, canvas);
controls.enableDamping = true;
controls.dampingFactor = 0.07;
controls.enablePan = false;
controls.minZoom = 0.7;
controls.maxZoom = 2.1;
controls.minPolarAngle = Math.PI * 0.18;
controls.maxPolarAngle = Math.PI * 0.46;
controls.target.set(0, 0.45, 0);
controls.mouseButtons.LEFT = null;
controls.mouseButtons.RIGHT = THREE.MOUSE.ROTATE;
controls.mouseButtons.MIDDLE = THREE.MOUSE.DOLLY;
controls.touches.ONE = null;
controls.touches.TWO = THREE.TOUCH.DOLLY_ROTATE;

const composer = new EffectComposer(renderer);
composer.addPass(new RenderPass(scene, camera));

const tiltShiftShader = {
  uniforms: {
    tDiffuse: { value: null },
    resolution: { value: new THREE.Vector2(window.innerWidth, window.innerHeight) },
    strength: { value: 0.85 },
    focus: { value: 0.5 },
  },
  vertexShader: `
    varying vec2 vUv;
    void main() {
      vUv = uv;
      gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
    }
  `,
  fragmentShader: `
    uniform sampler2D tDiffuse;
    uniform vec2 resolution;
    uniform float strength;
    uniform float focus;
    varying vec2 vUv;

    void main() {
      float distanceFromFocus = abs(vUv.y - focus);
      float blur = smoothstep(0.12, 0.47, distanceFromFocus) * strength;
      vec2 px = (1.0 / resolution) * (1.0 + blur * 5.5);
      vec4 color = texture2D(tDiffuse, vUv) * 0.28;
      color += texture2D(tDiffuse, vUv + vec2(px.x, 0.0)) * 0.10;
      color += texture2D(tDiffuse, vUv - vec2(px.x, 0.0)) * 0.10;
      color += texture2D(tDiffuse, vUv + vec2(0.0, px.y)) * 0.10;
      color += texture2D(tDiffuse, vUv - vec2(0.0, px.y)) * 0.10;
      color += texture2D(tDiffuse, vUv + px) * 0.08;
      color += texture2D(tDiffuse, vUv - px) * 0.08;
      color += texture2D(tDiffuse, vUv + vec2(px.x, -px.y)) * 0.08;
      color += texture2D(tDiffuse, vUv + vec2(-px.x, px.y)) * 0.08;
      float vignette = smoothstep(0.88, 0.28, distance(vUv, vec2(0.5)));
      color.rgb *= mix(0.88, 1.03, vignette);
      gl_FragColor = color;
    }
  `,
};

const tiltShiftPass = new ShaderPass(tiltShiftShader);
composer.addPass(tiltShiftPass);

const world = new THREE.Group();
scene.add(world);

const palette = {
  grass: "#809567",
  grassLight: "#9cac7e",
  earth: "#89745c",
  path: ["#cbb891", "#bfa984", "#d1c19f"],
  plaster: ["#dfcfae", "#c6b693", "#d6baa0", "#b7c0a2", "#d9d2bd"],
  roofs: ["#8d604c", "#6c7666", "#9f7359", "#826d58", "#657469"],
  wood: ["#6d5140", "#765c48", "#5d4a3d"],
  leaves: ["#567252", "#68825b", "#758e62", "#49664b"],
  leavesLight: ["#8aa06d", "#799462", "#98aa79"],
  flowers: ["#e1ae8f", "#e2cf8d", "#c29aae", "#f0d9b1", "#aab8d0"],
  water: "#6e9fa2",
};

const sharedMaterials = {
  earth: new THREE.MeshStandardMaterial({ color: palette.earth, roughness: 1 }),
  grass: new THREE.MeshStandardMaterial({ color: palette.grass, roughness: 1 }),
  grassLight: new THREE.MeshStandardMaterial({ color: palette.grassLight, roughness: 1 }),
  bark: new THREE.MeshStandardMaterial({ color: "#644b3b", roughness: 1 }),
  dark: new THREE.MeshStandardMaterial({ color: "#3f4137", roughness: 1 }),
  window: new THREE.MeshStandardMaterial({
    color: "#f0c77d",
    emissive: "#b36c32",
    emissiveIntensity: 0.32,
    roughness: 0.7,
  }),
  water: new THREE.MeshPhysicalMaterial({
    color: palette.water,
    roughness: 0.2,
    metalness: 0.05,
    transparent: true,
    opacity: 0.86,
  }),
  waterEdge: new THREE.LineBasicMaterial({ color: "#d3d7b1", transparent: true, opacity: 0.75 }),
};

const hemiLight = new THREE.HemisphereLight("#fff4cf", "#75826e", 2.4);
scene.add(hemiLight);

const sunLight = new THREE.DirectionalLight("#ffd79b", 3.6);
sunLight.position.set(-8, 14, 10);
sunLight.castShadow = true;
sunLight.shadow.mapSize.set(2048, 2048);
sunLight.shadow.camera.left = -14;
sunLight.shadow.camera.right = 14;
sunLight.shadow.camera.top = 14;
sunLight.shadow.camera.bottom = -14;
sunLight.shadow.camera.near = 1;
sunLight.shadow.camera.far = 42;
sunLight.shadow.bias = -0.0008;
scene.add(sunLight);

const fillLight = new THREE.DirectionalLight("#b7cfdd", 0.7);
fillLight.position.set(9, 8, -10);
scene.add(fillLight);

const island = new THREE.Group();
world.add(island);

const islandSide = new THREE.Mesh(
  new THREE.CylinderGeometry(10.8, 11.15, 0.86, 48),
  sharedMaterials.earth,
);
islandSide.position.y = -0.08;
islandSide.receiveShadow = true;
island.add(islandSide);

const islandTop = new THREE.Mesh(
  new THREE.CylinderGeometry(10.82, 10.82, 0.34, 64),
  sharedMaterials.grass,
);
islandTop.position.y = 0.44;
islandTop.receiveShadow = true;
island.add(islandTop);

const drawSurface = new THREE.Mesh(
  new THREE.CircleGeometry(10.65, 64),
  new THREE.MeshBasicMaterial({ transparent: true, opacity: 0, depthWrite: false }),
);
drawSurface.rotation.x = -Math.PI / 2;
drawSurface.position.y = 0.63;
scene.add(drawSurface);

const objectLayer = new THREE.Group();
world.add(objectLayer);

const decorativeLayer = new THREE.Group();
world.add(decorativeLayer);

const raycaster = new THREE.Raycaster();
const pointer = new THREE.Vector2();
const clock = new THREE.Clock();
const worldObjects = [];
const actionStack = [];
const swayingTrees = [];
const fireflies = [];
let activeTool = "cottage";
let isDrawing = false;
let previousPoint = null;
let currentAction = null;
let pointerId = null;
let spacing = Number(spacingSlider.value) / 100;
let goldenHour = true;
let toastTimer;
let audioContext;
let ambienceGain;
let birdTimer;

function material(color, options = {}) {
  return new THREE.MeshStandardMaterial({ color, roughness: 0.88, ...options });
}

function randomFrom(values) {
  return values[Math.floor(Math.random() * values.length)];
}

function randomBetween(min, max) {
  return min + Math.random() * (max - min);
}

function markShadows(group) {
  group.traverse((child) => {
    if (child.isMesh) {
      child.castShadow = true;
      child.receiveShadow = true;
    }
  });
}

function addWorldObject(group, type, options = {}) {
  group.userData.type = type;
  group.userData.countAs = options.countAs ?? type;
  objectLayer.add(group);
  worldObjects.push(group);
  if (currentAction) currentAction.groups.push(group);
  updateCounts();
  return group;
}

function removeWorldObject(group) {
  objectLayer.remove(group);
  const index = worldObjects.indexOf(group);
  if (index >= 0) worldObjects.splice(index, 1);
  updateCounts();
}

function restoreWorldObject(group) {
  objectLayer.add(group);
  if (!worldObjects.includes(group)) worldObjects.push(group);
  updateCounts();
}

function disposeGroup(group) {
  group.traverse((child) => {
    if (child.geometry) child.geometry.dispose();
  });
}

function clearWorldObjects() {
  while (worldObjects.length) {
    const group = worldObjects.pop();
    objectLayer.remove(group);
    disposeGroup(group);
  }
  swayingTrees.length = 0;
  actionStack.length = 0;
  updateCounts();
}

function createGrassTufts() {
  for (let i = 0; i < 150; i += 1) {
    const angle = Math.random() * Math.PI * 2;
    const radius = Math.sqrt(Math.random()) * 10.25;
    const group = new THREE.Group();
    const bladeCount = 2 + Math.floor(Math.random() * 3);
    for (let blade = 0; blade < bladeCount; blade += 1) {
      const height = randomBetween(0.12, 0.27);
      const mesh = new THREE.Mesh(
        new THREE.ConeGeometry(0.018, height, 3),
        Math.random() > 0.5 ? sharedMaterials.grassLight : sharedMaterials.grass,
      );
      mesh.position.set((blade - 1) * 0.045, height / 2, randomBetween(-0.04, 0.04));
      mesh.rotation.z = randomBetween(-0.16, 0.16);
      group.add(mesh);
    }
    group.position.set(Math.cos(angle) * radius, 0.62, Math.sin(angle) * radius);
    group.rotation.y = Math.random() * Math.PI;
    decorativeLayer.add(group);
  }
}

function createCottage(point, scale = 1, rotation = Math.random() * Math.PI * 2) {
  const group = new THREE.Group();
  const width = randomBetween(1.05, 1.45) * scale;
  const depth = randomBetween(0.85, 1.12) * scale;
  const height = randomBetween(0.72, 1.05) * scale;
  const wallMaterial = material(randomFrom(palette.plaster));
  const roofMaterial = material(randomFrom(palette.roofs));

  const body = new THREE.Mesh(new THREE.BoxGeometry(width, height, depth), wallMaterial);
  body.position.y = height / 2;
  group.add(body);

  const roof = new THREE.Mesh(
    new THREE.CylinderGeometry(depth * 0.78, depth * 0.78, width + 0.18 * scale, 4),
    roofMaterial,
  );
  roof.rotation.z = Math.PI / 2;
  roof.rotation.y = Math.PI / 4;
  roof.position.y = height + depth * 0.35;
  group.add(roof);

  const door = new THREE.Mesh(
    new THREE.PlaneGeometry(0.25 * scale, 0.43 * scale),
    material(randomFrom(palette.wood)),
  );
  door.position.set(0, 0.22 * scale, depth / 2 + 0.006);
  group.add(door);

  [-0.34, 0.34].forEach((x) => {
    if (Math.abs(x) > width * 0.42) return;
    const windowFrame = new THREE.Mesh(
      new THREE.PlaneGeometry(0.19 * scale, 0.2 * scale),
      sharedMaterials.window,
    );
    windowFrame.position.set(x * scale, height * 0.61, depth / 2 + 0.009);
    group.add(windowFrame);

    const crossV = new THREE.Mesh(
      new THREE.BoxGeometry(0.015 * scale, 0.2 * scale, 0.012),
      sharedMaterials.dark,
    );
    crossV.position.copy(windowFrame.position);
    crossV.position.z += 0.008;
    group.add(crossV);

    const crossH = new THREE.Mesh(
      new THREE.BoxGeometry(0.19 * scale, 0.015 * scale, 0.012),
      sharedMaterials.dark,
    );
    crossH.position.copy(windowFrame.position);
    crossH.position.z += 0.009;
    group.add(crossH);
  });

  if (Math.random() > 0.45) {
    const chimney = new THREE.Mesh(
      new THREE.BoxGeometry(0.16 * scale, 0.5 * scale, 0.17 * scale),
      material("#866b59"),
    );
    chimney.position.set(width * 0.27, height + depth * 0.45, -depth * 0.1);
    group.add(chimney);
  }

  const ivyCount = 2 + Math.floor(Math.random() * 4);
  for (let i = 0; i < ivyCount; i += 1) {
    const ivy = new THREE.Mesh(
      new THREE.IcosahedronGeometry(randomBetween(0.06, 0.12) * scale, 1),
      material(randomFrom(palette.leaves)),
    );
    ivy.position.set(
      -width / 2 - 0.015,
      randomBetween(0.12, height * 0.9),
      randomBetween(-depth * 0.4, depth * 0.4),
    );
    group.add(ivy);
  }

  group.position.set(point.x, 0.63, point.z);
  group.rotation.y = rotation;
  markShadows(group);
  return addWorldObject(group, "cottage");
}

function createWall(start, end) {
  const delta = end.clone().sub(start);
  const length = delta.length();
  if (length < 0.16) return null;

  const group = new THREE.Group();
  const height = randomBetween(0.78, 1.04);
  const thickness = 0.42;
  const wall = new THREE.Mesh(
    new THREE.BoxGeometry(length + 0.1, height, thickness),
    material(randomFrom(palette.plaster)),
  );
  wall.position.y = height / 2;
  group.add(wall);

  const cap = new THREE.Mesh(
    new THREE.BoxGeometry(length + 0.16, 0.14, thickness + 0.11),
    material(randomFrom(palette.roofs)),
  );
  cap.position.y = height + 0.04;
  group.add(cap);

  const windowSpacing = 0.8;
  const windowCount = Math.max(1, Math.floor(length / windowSpacing));
  for (let i = 0; i < windowCount; i += 1) {
    const x = windowCount === 1 ? 0 : -length / 2 + ((i + 0.5) * length) / windowCount;
    const windowMesh = new THREE.Mesh(
      new THREE.PlaneGeometry(0.19, 0.24),
      sharedMaterials.window,
    );
    windowMesh.position.set(x, height * 0.58, thickness / 2 + 0.008);
    group.add(windowMesh);
  }

  const midpoint = start.clone().add(end).multiplyScalar(0.5);
  const angle = Math.atan2(delta.z, delta.x);
  group.position.set(midpoint.x, 0.63, midpoint.z);
  group.rotation.y = -angle;
  group.userData.wall = true;
  group.userData.arches = [];
  group.userData.length = length;
  markShadows(group);
  return addWorldObject(group, "cottage");
}

function addArch(wallGroup, worldPoint) {
  const local = wallGroup.worldToLocal(worldPoint.clone());
  if (Math.abs(local.x) > wallGroup.userData.length / 2 + 0.2) return;
  if (wallGroup.userData.arches.some((x) => Math.abs(x - local.x) < 0.55)) return;

  const archShape = new THREE.Shape();
  archShape.moveTo(-0.27, 0);
  archShape.lineTo(-0.27, 0.39);
  archShape.quadraticCurveTo(-0.27, 0.77, 0, 0.8);
  archShape.quadraticCurveTo(0.27, 0.77, 0.27, 0.39);
  archShape.lineTo(0.27, 0);
  archShape.closePath();
  const archGeometry = new THREE.ShapeGeometry(archShape, 18);

  [-1, 1].forEach((side) => {
    const arch = new THREE.Mesh(archGeometry, sharedMaterials.dark);
    arch.position.set(local.x, 0.01, side * 0.216);
    if (side < 0) arch.rotation.y = Math.PI;
    wallGroup.add(arch);
  });
  wallGroup.userData.arches.push(local.x);
  showToast("A little arch appeared");
}

function createPathSegment(start, end, width = 0.55) {
  const delta = end.clone().sub(start);
  const length = delta.length();
  if (length < 0.08) return null;
  const group = new THREE.Group();
  const pathMaterial = material(randomFrom(palette.path));
  const path = new THREE.Mesh(
    new THREE.BoxGeometry(length + width * 0.45, 0.055, width),
    pathMaterial,
  );
  path.position.y = 0.025;
  group.add(path);

  const ends = [-length / 2, length / 2];
  ends.forEach((x) => {
    const endCap = new THREE.Mesh(
      new THREE.CylinderGeometry(width / 2, width / 2, 0.057, 18),
      pathMaterial,
    );
    endCap.position.set(x, 0.025, 0);
    group.add(endCap);
  });

  for (let i = 0; i < Math.ceil(length * 2); i += 1) {
    const pebble = new THREE.Mesh(
      new THREE.SphereGeometry(randomBetween(0.025, 0.055), 6, 4),
      material(Math.random() > 0.5 ? "#a99676" : "#ddcba8"),
    );
    pebble.scale.y = 0.35;
    pebble.position.set(randomBetween(-length / 2, length / 2), 0.065, randomBetween(-width * 0.32, width * 0.32));
    group.add(pebble);
  }

  const midpoint = start.clone().add(end).multiplyScalar(0.5);
  group.position.set(midpoint.x, 0.645, midpoint.z);
  group.rotation.y = -Math.atan2(delta.z, delta.x);
  group.userData.path = true;
  markShadows(group);
  const result = addWorldObject(group, "path", { countAs: null });

  worldObjects
    .filter((object) => object.userData.wall && object.position.distanceTo(midpoint) < 1.05)
    .forEach((wall) => addArch(wall, midpoint));
  return result;
}

function createPathDot(point) {
  const group = new THREE.Group();
  const path = new THREE.Mesh(
    new THREE.CylinderGeometry(0.3, 0.34, 0.055, 18),
    material(randomFrom(palette.path)),
  );
  group.add(path);
  group.position.set(point.x, 0.67, point.z);
  markShadows(group);
  return addWorldObject(group, "path", { countAs: null });
}

function createFenceSegment(start, end) {
  const delta = end.clone().sub(start);
  const length = delta.length();
  if (length < 0.18) return null;
  const group = new THREE.Group();
  const woodMaterial = material(randomFrom(palette.wood));
  const postCount = Math.max(2, Math.ceil(length / 0.72) + 1);

  for (let i = 0; i < postCount; i += 1) {
    const x = -length / 2 + (i * length) / (postCount - 1);
    const post = new THREE.Mesh(new THREE.CylinderGeometry(0.045, 0.055, 0.72, 6), woodMaterial);
    post.position.set(x, 0.36, 0);
    group.add(post);
    const cap = new THREE.Mesh(new THREE.ConeGeometry(0.068, 0.13, 6), woodMaterial);
    cap.position.set(x, 0.785, 0);
    group.add(cap);
  }

  [0.27, 0.57].forEach((height) => {
    const rail = new THREE.Mesh(new THREE.BoxGeometry(length, 0.075, 0.065), woodMaterial);
    rail.position.set(0, height, 0);
    group.add(rail);
  });

  const midpoint = start.clone().add(end).multiplyScalar(0.5);
  group.position.set(midpoint.x, 0.63, midpoint.z);
  group.rotation.y = -Math.atan2(delta.z, delta.x);
  markShadows(group);
  return addWorldObject(group, "fence", { countAs: null });
}

function createFencePost(point) {
  const group = new THREE.Group();
  const woodMaterial = material(randomFrom(palette.wood));
  const post = new THREE.Mesh(new THREE.CylinderGeometry(0.05, 0.06, 0.74, 6), woodMaterial);
  post.position.y = 0.37;
  group.add(post);
  const cap = new THREE.Mesh(new THREE.ConeGeometry(0.075, 0.14, 6), woodMaterial);
  cap.position.y = 0.81;
  group.add(cap);
  group.position.set(point.x, 0.63, point.z);
  markShadows(group);
  return addWorldObject(group, "fence", { countAs: null });
}

function createPond(point, scale = 1) {
  const group = new THREE.Group();
  const shape = new THREE.Shape();
  const points = [];
  const count = 14;
  for (let i = 0; i < count; i += 1) {
    const angle = (i / count) * Math.PI * 2;
    const radius = randomBetween(0.48, 0.73) * scale;
    points.push(new THREE.Vector2(Math.cos(angle) * radius, Math.sin(angle) * radius));
  }
  shape.moveTo(points[0].x, points[0].y);
  for (let i = 1; i < points.length; i += 1) shape.lineTo(points[i].x, points[i].y);
  shape.closePath();

  const water = new THREE.Mesh(new THREE.ShapeGeometry(shape, 18), sharedMaterials.water);
  water.rotation.x = -Math.PI / 2;
  group.add(water);

  const edgeGeometry = new THREE.BufferGeometry().setFromPoints(
    [...points, points[0]].map((p) => new THREE.Vector3(p.x, 0.012, p.y)),
  );
  group.add(new THREE.Line(edgeGeometry, sharedMaterials.waterEdge));

  const lilyCount = 1 + Math.floor(Math.random() * 3);
  for (let i = 0; i < lilyCount; i += 1) {
    const lily = new THREE.Mesh(
      new THREE.CircleGeometry(randomBetween(0.06, 0.1) * scale, 12, 0.25, Math.PI * 1.7),
      material(randomFrom(palette.leaves)),
    );
    lily.rotation.x = -Math.PI / 2;
    lily.rotation.z = Math.random() * Math.PI;
    lily.position.set(randomBetween(-0.28, 0.28) * scale, 0.025, randomBetween(-0.23, 0.23) * scale);
    group.add(lily);
  }

  group.position.set(point.x, 0.665, point.z);
  group.rotation.y = Math.random() * Math.PI;
  return addWorldObject(group, "pond");
}

function createTree(point, scale = 1) {
  const group = new THREE.Group();
  const height = randomBetween(1.15, 1.7) * scale;
  const trunk = new THREE.Mesh(
    new THREE.CylinderGeometry(0.075 * scale, 0.12 * scale, height, 7),
    sharedMaterials.bark,
  );
  trunk.position.y = height / 2;
  trunk.rotation.z = randomBetween(-0.04, 0.04);
  group.add(trunk);

  const crown = new THREE.Group();
  const leafMaterial = material(randomFrom(palette.leaves));
  const lightMaterial = material(randomFrom(palette.leavesLight));
  const clusterCount = 5 + Math.floor(Math.random() * 3);
  for (let i = 0; i < clusterCount; i += 1) {
    const size = randomBetween(0.32, 0.53) * scale;
    const cluster = new THREE.Mesh(
      new THREE.IcosahedronGeometry(size, 1),
      i % 3 === 0 ? lightMaterial : leafMaterial,
    );
    const angle = (i / clusterCount) * Math.PI * 2;
    cluster.position.set(
      Math.cos(angle) * randomBetween(0.14, 0.35) * scale,
      height + randomBetween(-0.05, 0.45) * scale,
      Math.sin(angle) * randomBetween(0.14, 0.35) * scale,
    );
    cluster.scale.y = randomBetween(0.78, 1.12);
    crown.add(cluster);
  }
  group.add(crown);
  group.userData.crown = crown;
  group.userData.swayOffset = Math.random() * Math.PI * 2;
  group.position.set(point.x, 0.63, point.z);
  group.rotation.y = Math.random() * Math.PI;
  markShadows(group);
  const result = addWorldObject(group, "tree");
  swayingTrees.push(group);
  return result;
}

function createFlowers(point, scale = 1) {
  const group = new THREE.Group();
  const stems = 4 + Math.floor(Math.random() * 5);
  for (let i = 0; i < stems; i += 1) {
    const angle = Math.random() * Math.PI * 2;
    const radius = Math.sqrt(Math.random()) * 0.42 * scale;
    const height = randomBetween(0.17, 0.34) * scale;
    const stem = new THREE.Mesh(
      new THREE.CylinderGeometry(0.009, 0.012, height, 5),
      sharedMaterials.grass,
    );
    stem.position.set(Math.cos(angle) * radius, height / 2, Math.sin(angle) * radius);
    group.add(stem);

    const flower = new THREE.Mesh(
      new THREE.IcosahedronGeometry(randomBetween(0.025, 0.055) * scale, 1),
      material(randomFrom(palette.flowers)),
    );
    flower.position.set(stem.position.x, height, stem.position.z);
    group.add(flower);
  }
  group.position.set(point.x, 0.63, point.z);
  return addWorldObject(group, "flowers", { countAs: null });
}

function createFireflies() {
  for (let i = 0; i < 16; i += 1) {
    const light = new THREE.Mesh(
      new THREE.SphereGeometry(0.018, 6, 6),
      new THREE.MeshBasicMaterial({ color: "#ffe3a2", transparent: true, opacity: 0.78 }),
    );
    const angle = Math.random() * Math.PI * 2;
    const radius = randomBetween(1.5, 9);
    light.position.set(Math.cos(angle) * radius, randomBetween(0.8, 2.2), Math.sin(angle) * radius);
    light.userData.origin = light.position.clone();
    light.userData.offset = Math.random() * Math.PI * 2;
    decorativeLayer.add(light);
    fireflies.push(light);
  }
}

function stampTool(tool, point, previous) {
  const safePoint = point.clone();
  const radius = Math.hypot(safePoint.x, safePoint.z);
  if (radius > 9.85) safePoint.multiplyScalar(9.85 / radius);

  switch (tool) {
    case "cottage":
      return previous ? createWall(previous, safePoint) : createCottage(safePoint, 0.85);
    case "path":
      return previous ? createPathSegment(previous, safePoint) : createPathDot(safePoint);
    case "fence":
      return previous ? createFenceSegment(previous, safePoint) : createFencePost(safePoint);
    case "pond":
      return createPond(safePoint, randomBetween(0.75, 1.05));
    case "tree":
      return createTree(safePoint, randomBetween(0.8, 1.1));
    case "flowers":
      return createFlowers(safePoint, randomBetween(0.8, 1.2));
    default:
      return null;
  }
}

function eraseAt(point) {
  let nearest = null;
  let nearestDistance = 1.05;
  worldObjects.forEach((object) => {
    const distance = object.position.distanceTo(point);
    if (distance < nearestDistance) {
      nearest = object;
      nearestDistance = distance;
    }
  });
  if (!nearest) return;
  removeWorldObject(nearest);
  currentAction.groups.push(nearest);
}

function pointerToGround(event) {
  const rect = canvas.getBoundingClientRect();
  pointer.x = ((event.clientX - rect.left) / rect.width) * 2 - 1;
  pointer.y = -((event.clientY - rect.top) / rect.height) * 2 + 1;
  raycaster.setFromCamera(pointer, camera);
  const hit = raycaster.intersectObject(drawSurface, false)[0];
  return hit?.point ?? null;
}

function toolSpacing(tool) {
  const base = {
    cottage: 0.7,
    path: 0.28,
    fence: 0.62,
    pond: 0.72,
    tree: 0.76,
    flowers: 0.48,
    erase: 0.4,
  }[tool];
  return base * (1.45 - spacing * 0.65);
}

function handlePointerDown(event) {
  if (event.button !== 0) return;
  const point = pointerToGround(event);
  if (!point) return;
  event.preventDefault();
  isDrawing = true;
  pointerId = event.pointerId;
  canvas.setPointerCapture(pointerId);
  previousPoint = point.clone();
  currentAction = { kind: activeTool === "erase" ? "remove" : "add", groups: [] };
  if (activeTool === "erase") eraseAt(point);
  else stampTool(activeTool, point, null);
}

function handlePointerMove(event) {
  cursorRing.style.left = `${event.clientX}px`;
  cursorRing.style.top = `${event.clientY}px`;
  if (!isDrawing || event.pointerId !== pointerId) return;
  const point = pointerToGround(event);
  if (!point || point.distanceTo(previousPoint) < toolSpacing(activeTool)) return;
  if (activeTool === "erase") eraseAt(point);
  else stampTool(activeTool, point, previousPoint);
  previousPoint = point.clone();
}

function handlePointerUp(event) {
  if (!isDrawing || event.pointerId !== pointerId) return;
  isDrawing = false;
  if (canvas.hasPointerCapture(pointerId)) canvas.releasePointerCapture(pointerId);
  if (currentAction?.groups.length) actionStack.push(currentAction);
  currentAction = null;
  previousPoint = null;
  pointerId = null;
}

function selectTool(tool) {
  activeTool = tool;
  toolButtons.forEach((button) => button.classList.toggle("active", button.dataset.tool === tool));
  cursorRing.style.borderColor = tool === "erase" ? "rgba(139, 84, 76, .65)" : "";
  showToast(
    {
      cottage: "Sketching little homes",
      path: "Winding a soft path",
      fence: "Placing a wonky fence",
      pond: "Lowering the meadow",
      tree: "Planting leafy friends",
      flowers: "Scattering wildflowers",
      erase: "Tidying things away",
    }[tool],
  );
}

function undo() {
  const action = actionStack.pop();
  if (!action) {
    showToast("Nothing to undo yet");
    return;
  }
  if (action.kind === "add") action.groups.forEach(removeWorldObject);
  else action.groups.forEach(restoreWorldObject);
  showToast("Undid the last doodle");
}

function updateCounts() {
  const count = (type) => worldObjects.filter((object) => object.userData.countAs === type).length;
  document.querySelector("#homeCount").textContent = count("cottage");
  document.querySelector("#treeCount").textContent = count("tree");
  document.querySelector("#pondCount").textContent = count("pond");
}

function showToast(message) {
  clearTimeout(toastTimer);
  toast.textContent = message;
  toast.classList.add("show");
  toastTimer = setTimeout(() => toast.classList.remove("show"), 1700);
}

function lineOfPoints(points, callback) {
  for (let i = 1; i < points.length; i += 1) callback(points[i - 1], points[i]);
}

function createStarterGlade(randomized = false) {
  clearWorldObjects();
  currentAction = null;

  const rotation = randomized ? Math.random() * Math.PI * 2 : 0;
  const rotatePoint = (x, z) =>
    new THREE.Vector3(
      x * Math.cos(rotation) - z * Math.sin(rotation),
      0,
      x * Math.sin(rotation) + z * Math.cos(rotation),
    );

  const pathPoints = [
    rotatePoint(-8.5, 2),
    rotatePoint(-6.5, 1.3),
    rotatePoint(-4.8, 0.1),
    rotatePoint(-2.3, -0.3),
    rotatePoint(0, 0.4),
    rotatePoint(2.6, 0),
    rotatePoint(5.3, -1.3),
    rotatePoint(8.2, -1.1),
  ];
  lineOfPoints(pathPoints, (a, b) => createPathSegment(a, b, 0.72));

  [
    [-4.9, 1.2, 0.2],
    [-2.4, 1.45, -0.14],
    [0.25, 1.65, 0.12],
    [3.2, 1.35, -0.06],
    [5.5, 0.7, -0.24],
  ].forEach(([x, z, r], index) => {
    const point = rotatePoint(x, z);
    createCottage(point, index === 2 ? 1.04 : randomBetween(0.82, 0.96), r - rotation);
  });

  const pondPoint = rotatePoint(4.8, -4.2);
  createPond(pondPoint, 1.75);
  createPond(rotatePoint(5.7, -4), 1.1);

  const fencePoints = [
    rotatePoint(-7, -2.7),
    rotatePoint(-4.9, -3.4),
    rotatePoint(-2.9, -3.1),
  ];
  lineOfPoints(fencePoints, createFenceSegment);

  const treeLocations = [
    [-7.4, -2.1],
    [-6.3, -4.4],
    [-4.5, -5.8],
    [-1.7, -5.3],
    [1.2, -4.9],
    [3.4, -5.6],
    [7.1, -3.4],
    [7.5, 2.4],
    [5.7, 4.5],
    [2.4, 5.8],
    [-0.8, 5.4],
    [-3.4, 5.7],
    [-6.2, 4.5],
    [-8.2, 2.7],
  ];
  treeLocations.forEach(([x, z]) => {
    const wobble = randomized ? 0.65 : 0.28;
    createTree(rotatePoint(x + randomBetween(-wobble, wobble), z + randomBetween(-wobble, wobble)), randomBetween(0.78, 1.2));
  });

  for (let i = 0; i < 18; i += 1) {
    const angle = Math.random() * Math.PI * 2;
    const radius = randomBetween(2.3, 8.7);
    createFlowers(rotatePoint(Math.cos(angle) * radius, Math.sin(angle) * radius), randomBetween(0.7, 1.15));
  }

  actionStack.length = 0;
  updateCounts();
  showToast(randomized ? "A fresh glade grew in" : "Welcome to your little glade");
}

function resetCamera() {
  camera.position.set(13, 14, 17);
  camera.zoom = 1;
  camera.updateProjectionMatrix();
  controls.target.set(0, 0.45, 0);
  controls.update();
  showToast("View tucked back into place");
}

function updateCameraFrustum() {
  const aspect = window.innerWidth / window.innerHeight;
  camera.left = (-viewSize * aspect) / 2;
  camera.right = (viewSize * aspect) / 2;
  camera.top = viewSize / 2;
  camera.bottom = -viewSize / 2;
  camera.updateProjectionMatrix();
}

function setTimeOfDay() {
  goldenHour = !goldenHour;
  timeSwitch.classList.toggle("is-on", goldenHour);
  timeName.textContent = goldenHour ? "Golden hour" : "Blue hour";
  seasonLabel.textContent = goldenHour ? "late summer · 4:37 pm" : "late summer · 8:12 pm";
  document.querySelector(".mood-icon").classList.toggle("sun", goldenHour);
  scene.background.set(goldenHour ? "#dce4d6" : "#9baeb0");
  scene.fog.color.set(goldenHour ? "#dce4d6" : "#9baeb0");
  sunLight.color.set(goldenHour ? "#ffd79b" : "#aabbd0");
  sunLight.intensity = goldenHour ? 3.6 : 1.6;
  hemiLight.color.set(goldenHour ? "#fff4cf" : "#c3d1df");
  hemiLight.groundColor.set(goldenHour ? "#75826e" : "#5a6970");
  hemiLight.intensity = goldenHour ? 2.4 : 1.7;
  fillLight.intensity = goldenHour ? 0.7 : 1.15;
  renderer.toneMappingExposure = goldenHour ? 1.05 : 0.78;
  fireflies.forEach((firefly) => {
    firefly.material.opacity = goldenHour ? 0.12 : 0.95;
  });
  showToast(goldenHour ? "The afternoon warmed up" : "Evening settled over the glade");
}

function createNoiseBuffer(context) {
  const buffer = context.createBuffer(1, context.sampleRate * 3, context.sampleRate);
  const data = buffer.getChannelData(0);
  let last = 0;
  for (let i = 0; i < data.length; i += 1) {
    const white = Math.random() * 2 - 1;
    last = last * 0.985 + white * 0.015;
    data[i] = last * 2.5;
  }
  return buffer;
}

function playBird() {
  if (!audioContext || audioContext.state !== "running") return;
  const now = audioContext.currentTime;
  const oscillator = audioContext.createOscillator();
  const gain = audioContext.createGain();
  oscillator.type = "sine";
  oscillator.frequency.setValueAtTime(randomBetween(1250, 1750), now);
  oscillator.frequency.exponentialRampToValueAtTime(randomBetween(1900, 2500), now + 0.12);
  oscillator.frequency.exponentialRampToValueAtTime(randomBetween(1300, 1700), now + 0.28);
  gain.gain.setValueAtTime(0, now);
  gain.gain.linearRampToValueAtTime(0.018, now + 0.035);
  gain.gain.exponentialRampToValueAtTime(0.001, now + 0.35);
  oscillator.connect(gain).connect(ambienceGain);
  oscillator.start(now);
  oscillator.stop(now + 0.38);
}

async function toggleSound() {
  let justCreated = false;
  if (!audioContext) {
    audioContext = new AudioContext();
    justCreated = true;
    ambienceGain = audioContext.createGain();
    ambienceGain.gain.value = 0.58;
    ambienceGain.connect(audioContext.destination);

    const noise = audioContext.createBufferSource();
    noise.buffer = createNoiseBuffer(audioContext);
    noise.loop = true;
    const filter = audioContext.createBiquadFilter();
    filter.type = "lowpass";
    filter.frequency.value = 720;
    const noiseGain = audioContext.createGain();
    noiseGain.gain.value = 0.12;
    noise.connect(filter).connect(noiseGain).connect(ambienceGain);
    noise.start();

    const hum = audioContext.createOscillator();
    const humGain = audioContext.createGain();
    hum.type = "sine";
    hum.frequency.value = 94;
    humGain.gain.value = 0.006;
    hum.connect(humGain).connect(ambienceGain);
    hum.start();
    birdTimer = window.setInterval(playBird, 4800);
  }

  if (audioContext.state === "running" && !justCreated) {
    await audioContext.suspend();
    soundButton.classList.remove("is-on");
    soundButton.setAttribute("aria-pressed", "false");
    showToast("Meadow sounds tucked away");
  } else {
    await audioContext.resume();
    soundButton.classList.add("is-on");
    soundButton.setAttribute("aria-pressed", "true");
    playBird();
    showToast("Meadow sounds are on");
  }
}

function exportPostcard() {
  composer.render();
  const link = document.createElement("a");
  link.download = `moss-and-mortar-${Date.now()}.png`;
  link.href = renderer.domElement.toDataURL("image/png");
  link.click();
  showToast("Postcard saved");
}

function resize() {
  renderer.setSize(window.innerWidth, window.innerHeight);
  composer.setSize(window.innerWidth, window.innerHeight);
  tiltShiftPass.uniforms.resolution.value.set(
    window.innerWidth * renderer.getPixelRatio(),
    window.innerHeight * renderer.getPixelRatio(),
  );
  updateCameraFrustum();
}

toolButtons.forEach((button) => {
  button.addEventListener("click", () => selectTool(button.dataset.tool));
});

undoButton.addEventListener("click", undo);
resetCameraButton.addEventListener("click", resetCamera);
newGladeButton.addEventListener("click", () => createStarterGlade(true));
exportButton.addEventListener("click", exportPostcard);
soundButton.addEventListener("click", toggleSound);
timeButton.addEventListener("click", setTimeOfDay);

spacingSlider.addEventListener("input", () => {
  spacing = Number(spacingSlider.value) / 100;
  spacingSlider.style.background = `linear-gradient(90deg, #6f876f 0 ${spacingSlider.value}%, #d5d8cd ${spacingSlider.value}% 100%)`;
  spacingValue.textContent = spacing < 0.5 ? "snug" : spacing > 0.77 ? "sparse" : "airy";
});

canvas.addEventListener("pointerdown", handlePointerDown);
canvas.addEventListener("pointermove", handlePointerMove);
canvas.addEventListener("pointerup", handlePointerUp);
canvas.addEventListener("pointercancel", handlePointerUp);
canvas.addEventListener("pointerenter", () => {
  cursorRing.style.display = "block";
});
canvas.addEventListener("pointerleave", () => {
  if (!isDrawing) cursorRing.style.display = "none";
});
canvas.addEventListener("contextmenu", (event) => event.preventDefault());
window.addEventListener("resize", resize);

window.addEventListener("keydown", (event) => {
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "z") {
    event.preventDefault();
    undo();
    return;
  }
  const shortcuts = {
    1: "cottage",
    2: "path",
    3: "fence",
    4: "pond",
    5: "tree",
    6: "flowers",
    e: "erase",
  };
  const tool = shortcuts[event.key.toLowerCase()];
  if (tool) selectTool(tool);
});

function animate() {
  requestAnimationFrame(animate);
  const elapsed = clock.getElapsedTime();
  controls.update();

  swayingTrees.forEach((tree) => {
    if (!tree.parent || !tree.userData.crown) return;
    tree.userData.crown.rotation.z =
      Math.sin(elapsed * 0.72 + tree.userData.swayOffset) * 0.012;
    tree.userData.crown.rotation.x =
      Math.cos(elapsed * 0.54 + tree.userData.swayOffset) * 0.008;
  });

  fireflies.forEach((firefly) => {
    const offset = firefly.userData.offset;
    firefly.position.x = firefly.userData.origin.x + Math.sin(elapsed * 0.43 + offset) * 0.25;
    firefly.position.y = firefly.userData.origin.y + Math.sin(elapsed * 0.78 + offset) * 0.16;
    firefly.position.z = firefly.userData.origin.z + Math.cos(elapsed * 0.37 + offset) * 0.25;
  });

  composer.render();
}

createGrassTufts();
createFireflies();
updateCameraFrustum();
createStarterGlade(false);
animate();

window.addEventListener("beforeunload", () => {
  if (birdTimer) window.clearInterval(birdTimer);
});
