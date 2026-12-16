// Interactive real-time 3D Vane mascot for xf.dataformtools.com
// Loads site/vane.glb once via Three.js and drives every [data-vane] stage
// (Hero interactive 3D showcase + live reactive gatekeeper beside the xf web demo).

const STATIC_MODE = /[?&]static\b/.test(location.search);
const REDUCED = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;

const STATES = {
  pass: {
    label: 'Gate open',
    armDeg: 74,
    dialDeg: 0,
    color: 0x24eb48,
    jewelColor: 0x0c7a26,
    tipEnergy: 2.2,
    cssColor: 'var(--accent)',
    eyeUrl: 'vane-eyes-pass.webp',
  },
  warn: {
    label: 'Cost warning',
    armDeg: 118,
    dialDeg: 70,
    color: 0xff8b14,
    jewelColor: 0xa64904,
    tipEnergy: 2.8,
    cssColor: 'var(--warn)',
    eyeUrl: 'vane-eyes-warn.webp',
  },
  critical: {
    label: 'Merge blocked',
    armDeg: 180,
    dialDeg: 145,
    color: 0xff2b26,
    jewelColor: 0x990a08,
    tipEnergy: 3.8,
    cssColor: 'var(--danger)',
    eyeUrl: 'vane-eyes-critical.webp',
  },
};

const STATE_ORDER = ['pass', 'warn', 'critical'];

function isLightTheme() {
  const t = document.documentElement.getAttribute('data-theme');
  if (t === 'light') return true;
  if (t === 'dark') return false;
  return Boolean(window.matchMedia && window.matchMedia('(prefers-color-scheme: light)').matches);
}

class Spring {
  constructor(value, stiffness = 170, damping = 16) {
    this.x = value;
    this.target = value;
    this.v = 0;
    this.k = stiffness;
    this.d = damping;
  }
  step(dt) {
    const f = (this.target - this.x) * this.k - this.v * this.d;
    this.v += f * dt;
    this.x += this.v * dt;
    return this.x;
  }
}

async function boot() {
  const hosts = Array.from(document.querySelectorAll('[data-vane]'));
  if (!hosts.length || STATIC_MODE) return;

  // Quick WebGL probe so non-WebGL browsers keep the crisp Cycles WebP poster
  try {
    const probe = document.createElement('canvas');
    if (!probe.getContext('webgl2') && !probe.getContext('webgl')) return;
  } catch {
    return;
  }

  let THREE, GLTFLoader, RoomEnvironment;
  try {
    const [threeMod, gltfMod, envMod] = await Promise.all([
      import('three'),
      import('three/addons/loaders/GLTFLoader.js'),
      import('three/addons/environments/RoomEnvironment.js'),
    ]);
    THREE = threeMod;
    GLTFLoader = gltfMod.GLTFLoader;
    RoomEnvironment = envMod.RoomEnvironment;
  } catch (err) {
    console.warn('[vane] Three.js load skipped, keeping poster fallback:', err);
    return;
  }

  const loader = new GLTFLoader();
  const texLoader = new THREE.TextureLoader();

  const loadTex = (url) =>
    new Promise((resolve) => {
      texLoader.load(
        url,
        (tex) => {
          tex.flipY = false;
          tex.colorSpace = THREE.SRGBColorSpace;
          tex.anisotropy = 4;
          resolve(tex);
        },
        undefined,
        () => resolve(null)
      );
    });

  let gltf;
  const eyeTextures = {};
  try {
    const [loadedGltf, tPass, tWarn, tCrit] = await Promise.all([
      loader.loadAsync('vane.glb'),
      loadTex(STATES.pass.eyeUrl),
      loadTex(STATES.warn.eyeUrl),
      loadTex(STATES.critical.eyeUrl),
    ]);
    gltf = loadedGltf;
    eyeTextures.pass = tPass;
    eyeTextures.warn = tWarn;
    eyeTextures.critical = tCrit;
  } catch (err) {
    console.warn('[vane] GLB load failed, keeping poster fallback:', err);
    return;
  }

  const instances = hosts.map((host) => createVaneStage(host, gltf, eyeTextures, THREE, RoomEnvironment));

  // Sync lighting cleanly when user toggles Light <-> Dark theme
  const refreshThemes = () => instances.forEach((inst) => inst.applyTheme(isLightTheme()));
  new MutationObserver(refreshThemes).observe(document.documentElement, {
    attributes: true,
    attributeFilter: ['data-theme'],
  });
  if (window.matchMedia) {
    const mq = window.matchMedia('(prefers-color-scheme: light)');
    if (mq.addEventListener) mq.addEventListener('change', refreshThemes);
  }

  // Listen for live state updates from the xf web interactive demo (demo.js)
  const syncDemo = (detail) => {
    if (!detail) return;
    instances.forEach((inst) => {
      if (inst.role === 'demo') {
        inst.setState(detail.state || 'pass', { caption: detail.caption, sub: detail.sub });
      }
    });
  };
  window.addEventListener('xfd:state', (e) => syncDemo(e.detail));
  if (window.__xfdLastState) syncDemo(window.__xfdLastState);

  // Subtle pointer look-at for the Hero Vane
  let pointerX = 0;
  let pointerY = 0;
  window.addEventListener(
    'pointermove',
    (e) => {
      pointerX = (e.clientX / Math.max(1, window.innerWidth)) * 2 - 1;
      pointerY = (e.clientY / Math.max(1, window.innerHeight)) * 2 - 1;
      instances.forEach((inst) => {
        if (inst.role === 'hero') inst.setLook(pointerX, pointerY);
      });
    },
    { passive: true }
  );

  // Subtle Hero chapter-index hover reactions
  document.querySelectorAll('.hero .index a').forEach((link) => {
    const href = link.getAttribute('href') || '';
    link.addEventListener('mouseenter', () => {
      const hero = instances.find((i) => i.role === 'hero');
      if (!hero || hero.userPinned) return;
      if (href === '#cost') hero.setState('warn', { fromHover: true });
      else if (href === '#impact' || href === '#ci') hero.setState('critical', { fromHover: true });
      else hero.setState('pass', { fromHover: true });
    });
  });
}

function createVaneStage(host, gltf, eyeTextures, THREE, RoomEnvironment) {
  const role = host.getAttribute('data-vane') || 'hero';
  const initialState = host.getAttribute('data-vane-initial') || 'pass';
  const stageEl = host.querySelector('.vane-canvas-wrap') || host;

  const renderer = new THREE.WebGLRenderer({
    antialias: true,
    alpha: true,
    powerPreference: 'high-performance',
  });
  renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
  renderer.outputColorSpace = THREE.SRGBColorSpace;
  renderer.toneMapping = THREE.ACESFilmicToneMapping;
  renderer.toneMappingExposure = 1.16;

  const scene = new THREE.Scene();

  // Procedural studio reflections (zero HDRI download!)
  const pmrem = new THREE.PMREMGenerator(renderer);
  const envTex = pmrem.fromScene(new RoomEnvironment(), 0.04).texture;
  scene.environment = envTex;
  scene.environmentIntensity = isLightTheme() ? 1.12 : 0.92;

  const camera = new THREE.PerspectiveCamera(32, 1, 0.1, 30);
  if (role === 'demo') {
    camera.position.set(0.32, 1.54, 5.75);
    camera.lookAt(0.24, 1.12, 0);
  } else {
    camera.position.set(0.28, 1.48, 5.35);
    camera.lookAt(0.22, 1.12, 0);
  }

  // Clone Vane cleanly with independent materials so Hero & Demo can show different states simultaneously!
  const model = gltf.scene.clone(true);
  let vaneRoot = model.getObjectByName('Vane_Root') || model;
  let armPivot = null;
  let crownPivot = null;
  let eyesMat = null;
  let jewelMat = null;
  let tipMat = null;

  model.traverse((obj) => {
    if (obj.name === 'Vane_Arm_Pivot') armPivot = obj;
    if (obj.name === 'Vane_Crown_Pivot') crownPivot = obj;
    if (obj.isMesh && obj.material) {
      const m = obj.material.clone();
      if (obj.name === 'Vane_VisorGlass') {
        obj.material = new THREE.MeshPhysicalMaterial({
          color: 0x0b100e,
          metalness: 0.08,
          roughness: 0.08,
          clearcoat: 1.0,
          clearcoatRoughness: 0.06,
          transparent: true,
          opacity: 0.22,
          depthWrite: false,
        });
      } else if (obj.name === 'Vane_EyesScreen') {
        m.emissive = new THREE.Color(0xffffff);
        m.emissiveIntensity = 1.45;
        m.roughness = 0.2;
        m.toneMapped = false;
        eyesMat = m;
        obj.material = m;
      } else if (obj.name === 'Vane_StatusJewel') {
        m.roughness = 0.12;
        m.metalness = 0.05;
        m.emissiveIntensity = 1.35;
        jewelMat = m;
        obj.material = m;
      } else if (obj.name === 'Vane_ArmTipCyl' || obj.name === 'Vane_ArmTipCap') {
        if (!tipMat) {
          m.roughness = 0.22;
          m.emissiveIntensity = 1.65;
          tipMat = m;
        }
        obj.material = tipMat;
      } else if (obj.name === 'Vane_BrassPlinth' || obj.name === 'Vane_CrownDial' || obj.name === 'Vane_HingeDrum' || obj.name === 'Vane_HingeCap') {
        m.color = new THREE.Color(0xc49545);
        m.metalness = 0.90;
        m.roughness = obj.name.includes('Dial') || obj.name.includes('Drum') ? 0.30 : 0.24;
        obj.material = m;
      } else if (obj.name === 'Vane_Body' || obj.name === 'Vane_VisorBezel') {
        m.color = new THREE.Color(0x161c1a);
        m.metalness = 0.26;
        m.roughness = 0.36;
        obj.material = m;
      } else {
        obj.material = m;
      }
    }
  });

  scene.add(model);

  // Studio three-point lighting + dynamic tip status light
  const keyLight = new THREE.DirectionalLight(0xfff4e4, 2.2);
  keyLight.position.set(3.2, 4.8, 3.8);
  scene.add(keyLight);

  const rimLight = new THREE.DirectionalLight(0x9adbb0, 1.35);
  rimLight.position.set(-3.4, 2.6, -2.5);
  scene.add(rimLight);

  const fillLight = new THREE.HemisphereLight(0xdff2e6, 0x1a1e1c, 0.75);
  scene.add(fillLight);

  const tipLight = new THREE.PointLight(0x24eb48, 2.2, 5.0, 1.6);
  tipLight.position.set(1.4, 1.8, 0.7);
  scene.add(tipLight);

  const baseArmZ = armPivot ? armPivot.rotation.z : 0;

  // Spring physics state
  const armSpring = new Spring(STATES[initialState].armDeg, 220, 14);
  const dialSpring = new Spring(STATES[initialState].dialDeg, 160, 16);
  const yawSpring = new Spring(-0.18, 95, 13);
  const pitchSpring = new Spring(0.03, 95, 13);
  const hopSpring = new Spring(0, 260, 15);
  const squashSpring = new Spring(1, 300, 16);

  let currentState = initialState;
  let userPinned = false;
  let lookX = 0;
  let lookY = 0;
  let dragYaw = 0;
  let dragPitch = 0;
  let isDragging = false;
  let dragMoved = false;
  let lastX = 0;
  let lastY = 0;
  let visible = true;
  let timeSec = Math.random() * 6;

  // Color targets for silky live crossfade
  const curColor = new THREE.Color(STATES[initialState].color);
  const targetColor = new THREE.Color(STATES[initialState].color);
  const curJewel = new THREE.Color(STATES[initialState].jewelColor);
  const targetJewel = new THREE.Color(STATES[initialState].jewelColor);
  let targetTipEnergy = STATES[initialState].tipEnergy;

  function applyTheme(light) {
    scene.environmentIntensity = light ? 0.96 : 0.92;
    keyLight.intensity = light ? 2.15 : 2.15;
    fillLight.intensity = light ? 0.85 : 0.72;
    renderer.toneMappingExposure = light ? 1.08 : 1.15;
  }
  applyTheme(isLightTheme());

  function updateUI(stateName, opts = {}) {
    host.setAttribute('data-state', stateName);
    host.querySelectorAll('[data-vane-state]').forEach((btn) => {
      btn.setAttribute('aria-pressed', btn.getAttribute('data-vane-state') === stateName ? 'true' : 'false');
    });
    const capEl = host.querySelector('[data-vane-caption]');
    const subEl = host.querySelector('[data-vane-sub]');
    if (capEl && opts.caption) capEl.textContent = opts.caption;
    else if (capEl && !opts.keepCaption) {
      capEl.textContent = STATES[stateName].label;
    }
    if (subEl && opts.sub !== undefined) subEl.textContent = opts.sub;
  }

  function setState(nextState, opts = {}) {
    if (!STATES[nextState]) return;
    const prev = currentState;
    currentState = nextState;
    const cfg = STATES[nextState];

    armSpring.target = cfg.armDeg;
    dialSpring.target = cfg.dialDeg;
    targetColor.setHex(cfg.color);
    targetJewel.setHex(cfg.jewelColor);
    targetTipEnergy = cfg.tipEnergy;

    if (eyesMat && eyeTextures[nextState]) {
      eyesMat.map = eyeTextures[nextState];
      eyesMat.emissiveMap = eyeTextures[nextState];
      eyesMat.needsUpdate = true;
    }

    if (!REDUCED && prev !== nextState) {
      if (nextState === 'critical') {
        // Punchy slam impulse + subtle desk recoil squash!
        armSpring.v += 180;
        squashSpring.v = -2.2;
      } else if (nextState === 'pass') {
        // Happy little gate-open hop!
        hopSpring.v = 2.8;
        squashSpring.v = 1.4;
      }
    }

    updateUI(nextState, opts);
  }

  // Initialize materials & UI to initialState
  setState(initialState, { keepCaption: true });
  armSpring.x = STATES[initialState].armDeg;
  dialSpring.x = STATES[initialState].dialDeg;

  // Mount canvas cleanly over poster and fade poster out once WebGL paints frame 1
  const canvas = renderer.domElement;
  canvas.className = 'vane-canvas';
  canvas.setAttribute('aria-hidden', 'true');
  stageEl.appendChild(canvas);

  function resize() {
    const rect = stageEl.getBoundingClientRect();
    const w = Math.max(1, Math.round(rect.width));
    const h = Math.max(1, Math.round(rect.height));
    renderer.setSize(w, h, false);
    camera.aspect = w / h;
    camera.updateProjectionMatrix();
  }
  resize();
  if ('ResizeObserver' in window) {
    new ResizeObserver(resize).observe(stageEl);
  } else {
    window.addEventListener('resize', resize);
  }

  // Drag-to-orbit + click-to-cycle state
  stageEl.addEventListener('pointerdown', (e) => {
    isDragging = true;
    dragMoved = false;
    lastX = e.clientX;
    lastY = e.clientY;
    stageEl.setPointerCapture && stageEl.setPointerCapture(e.pointerId);
    stageEl.classList.add('is-dragging');
  });

  stageEl.addEventListener('pointermove', (e) => {
    if (!isDragging) return;
    const dx = e.clientX - lastX;
    const dy = e.clientY - lastY;
    if (Math.abs(dx) + Math.abs(dy) > 3) dragMoved = true;
    dragYaw += dx * 0.011;
    dragPitch = Math.max(-0.35, Math.min(0.42, dragPitch + dy * 0.008));
    lastX = e.clientX;
    lastY = e.clientY;
  });

  function endDrag() {
    if (!isDragging) return;
    isDragging = false;
    stageEl.classList.remove('is-dragging');
    if (!dragMoved) {
      userPinned = true;
      const next = STATE_ORDER[(STATE_ORDER.indexOf(currentState) + 1) % STATE_ORDER.length];
      setState(next);
    }
    dragYaw = 0;
    dragPitch = 0;
  }
  stageEl.addEventListener('pointerup', endDrag);
  stageEl.addEventListener('pointercancel', endDrag);
  stageEl.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      userPinned = true;
      const next = STATE_ORDER[(STATE_ORDER.indexOf(currentState) + 1) % STATE_ORDER.length];
      setState(next);
    }
  });

  // Explicit state pill buttons (e.g. Pass · Warn · Block in Hero)
  host.querySelectorAll('[data-vane-state]').forEach((btn) => {
    btn.addEventListener('click', () => {
      userPinned = true;
      setState(btn.getAttribute('data-vane-state'));
    });
  });

  // Pause GPU animation whenever offscreen
  if ('IntersectionObserver' in window) {
    new IntersectionObserver(
      (entries) => {
        visible = entries[0] ? entries[0].isIntersecting : true;
      },
      { threshold: 0.01 }
    ).observe(stageEl);
  }

  let prevTs = performance.now();
  let firstFramePainted = false;

  function tick(ts) {
    requestAnimationFrame(tick);
    if (!visible) {
      prevTs = ts;
      return;
    }
    const dt = Math.min(0.05, Math.max(0.001, (ts - prevTs) / 1000));
    prevTs = ts;
    timeSec += dt;

    // Step springs
    const armDeg = REDUCED ? armSpring.target : armSpring.step(dt);
    const dialDeg = REDUCED ? dialSpring.target : dialSpring.step(dt);
    const hopY = REDUCED ? 0 : Math.max(0, hopSpring.step(dt) * 0.12);
    const sq = REDUCED ? 1 : Math.max(0.9, Math.min(1.1, squashSpring.step(dt)));

    const breathe = REDUCED ? 0 : Math.sin(timeSec * 2.1) * 0.022;
    const armIdle = REDUCED ? 0 : Math.sin(timeSec * 2.1 + 0.6) * (currentState === 'pass' ? 1.6 : 0.4);

    if (isDragging) {
      yawSpring.target = dragYaw - 0.16;
      pitchSpring.target = dragPitch + 0.02;
    } else if (role === 'hero' && !REDUCED) {
      yawSpring.target = -0.16 + lookX * 0.24;
      pitchSpring.target = 0.02 + lookY * 0.09;
    } else {
      yawSpring.target = -0.18 + (REDUCED ? 0 : Math.sin(timeSec * 0.9) * 0.06);
      pitchSpring.target = 0.02;
    }

    const yaw = REDUCED && !isDragging ? -0.18 : yawSpring.step(dt);
    const pitch = REDUCED && !isDragging ? 0.02 : pitchSpring.step(dt);

    vaneRoot.position.y = breathe + hopY;
    vaneRoot.rotation.y = yaw;
    vaneRoot.rotation.x = pitch;
    const invSq = 1 / Math.sqrt(sq);
    vaneRoot.scale.set(invSq, sq, invSq);

    if (armPivot) {
      armPivot.rotation.z = baseArmZ + THREE.MathUtils.degToRad(armDeg + armIdle - 74);
    }
    if (crownPivot) {
      crownPivot.rotation.y = THREE.MathUtils.degToRad(dialDeg);
    }

    // Smoothly blend emissive & point light status colors
    const cLerp = Math.min(1, dt * 10);
    curColor.lerp(targetColor, cLerp);
    curJewel.lerp(targetJewel, cLerp);
    tipLight.color.copy(curColor);
    tipLight.intensity += (targetTipEnergy - tipLight.intensity) * cLerp;
    rimLight.color.lerp(curColor, cLerp * 0.45);

    if (jewelMat) {
      jewelMat.color.copy(curJewel);
      jewelMat.emissive.copy(curColor);
    }
    if (tipMat) {
      tipMat.color.copy(curColor);
      tipMat.emissive.copy(curColor);
    }

    renderer.render(scene, camera);
    if (!firstFramePainted) {
      firstFramePainted = true;
      host.classList.add('vane-ready');
    }
  }
  requestAnimationFrame(tick);

  return {
    role,
    get userPinned() {
      return userPinned;
    },
    setState,
    applyTheme,
    setLook(nx, ny) {
      lookX = nx;
      lookY = ny;
    },
  };
}

if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', boot);
} else {
  boot();
}
