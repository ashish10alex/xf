#!/usr/bin/env python3
"""
Animate all 9 cinematic shots (frames 1..1020 @ 30fps = 0:00.0..0:34.0) in Blender 5.3.0 Cycles
with the live animated Remotion MacBookScreen MP4 mapped onto the MacBook Pro screen!

Usage:
  blender --background launch-video/blender/xf_studio.blend \
          --python launch-video/blender/animate_film.py -- [--start 1] [--end 1020] [--samples 16] [--res 1280x720]
"""
import math
import os
import sys
import time
import bpy
from mathutils import Vector

SCRIPT_DIR = os.path.dirname(os.path.abspath(__file__))
LAUNCH_DIR = os.path.abspath(os.path.join(SCRIPT_DIR, ".."))
TEX_DIR = os.path.join(SCRIPT_DIR, "textures")
FRAMES_DIR = os.path.join(LAUNCH_DIR, "out", "frames_3d")
SCREEN_MP4 = os.path.join(LAUNCH_DIR, "out", "macbook_screen.mp4")
os.makedirs(FRAMES_DIR, exist_ok=True)

STATE_VISUALS = {
    "pass": {
        "eyes": os.path.join(TEX_DIR, "eyes_pass.png"),
        "color": (0.14, 0.92, 0.28),
        "jewel": (0.01, 0.36, 0.08),
        "energy": 10.0,
    },
    "warn": {
        "eyes": os.path.join(TEX_DIR, "eyes_warn.png"),
        "color": (1.0, 0.48, 0.02),
        "jewel": (0.62, 0.24, 0.005),
        "energy": 13.0,
    },
    "critical": {
        "eyes": os.path.join(TEX_DIR, "eyes_critical.png"),
        "color": (1.0, 0.05, 0.04),
        "jewel": (0.58, 0.01, 0.01),
        "energy": 20.0,
    },
}


def parse_args():
    argv = sys.argv[sys.argv.index("--") + 1:] if "--" in sys.argv else []
    opts = {"start": 1, "end": 816, "samples": 10, "w": 1280, "h": 720, "step": 1, "fps": 24, "out_dir": "frames_24"}
    i = 0
    while i < len(argv):
        k = argv[i]
        if k == "--start" and i + 1 < len(argv):
            opts["start"] = int(argv[i + 1]); i += 2
        elif k == "--end" and i + 1 < len(argv):
            opts["end"] = int(argv[i + 1]); i += 2
        elif k == "--samples" and i + 1 < len(argv):
            opts["samples"] = int(argv[i + 1]); i += 2
        elif k == "--step" and i + 1 < len(argv):
            opts["step"] = int(argv[i + 1]); i += 2
        elif k == "--fps" and i + 1 < len(argv):
            opts["fps"] = int(argv[i + 1]); i += 2
        elif k == "--out-dir" and i + 1 < len(argv):
            opts["out_dir"] = argv[i + 1]; i += 2
        elif k == "--res" and i + 1 < len(argv):
            w, h = argv[i + 1].lower().split("x")
            opts["w"], opts["h"] = int(w), int(h); i += 2
        else:
            i += 1
    return opts


def ease_in_out(t):
    t = max(0.0, min(1.0, t))
    return t * t * (3.0 - 2.0 * t)


def ease_out_cubic(t):
    t = max(0.0, min(1.0, t))
    return 1.0 - (1.0 - t) ** 3


def ease_in_cubic(t):
    t = max(0.0, min(1.0, t))
    return t ** 3


def lerp(a, b, t):
    return a + (b - a) * t


def lerp_vec(a, b, t):
    return Vector((lerp(a[0], b[0], t), lerp(a[1], b[1], t), lerp(a[2], b[2], t)))


def screen_world_point(u, v):
    """Map normalized screen coords u in [-1,1] (left..right), v in [-1,1] (bottom..top)
    to world coordinates on the MacBook Pro screen!"""
    scr = bpy.data.objects["MacBook_Screen"]
    # MacBook_Screen is a 1x1 plane scaled (5.06, 3.12, 1.0) in local coords
    local_pt = Vector((u * 0.5, v * 0.5, 0.0))
    return scr.matrix_world @ local_pt


def screen_world_normal():
    scr = bpy.data.objects["MacBook_Screen"]
    # Plane local +Z points toward viewer (check orientation: plane rotated +90 deg X so +Z -> -Y!)
    m3 = scr.matrix_world.to_3x3().normalized()
    n = m3 @ Vector((0.0, 0.0, 1.0))
    # Ensure normal points generally toward -Y (camera side)
    if n.y > 0:
        n = -n
    return n.normalized()


def screen_world_axes():
    scr = bpy.data.objects["MacBook_Screen"]
    m3 = scr.matrix_world.to_3x3().normalized()
    right = (m3 @ Vector((1.0, 0.0, 0.0))).normalized()
    up = (m3 @ Vector((0.0, 1.0, 0.0))).normalized()
    fwd = screen_world_normal()
    return right, up, fwd


def setup_video_screen_texture():
    mat = bpy.data.materials["MacBook_Screen"]
    nt = mat.node_tree
    tex = nt.nodes["ScreenTex"]
    img = bpy.data.images.load(SCREEN_MP4, check_existing=True)
    img.source = "MOVIE"
    img.colorspace_settings.name = "sRGB"
    tex.image = img
    tex.image_user.frame_duration = 1020
    tex.image_user.frame_start = 1
    tex.image_user.frame_offset = 0
    tex.image_user.use_auto_refresh = True
    tex.image_user.use_cyclic = False
    # Nano-texture anti-glare MacBook Pro screen: crisp UI, zero distracting white softbox glare!
    bsdf = nt.nodes["Principled BSDF"]
    bsdf.inputs["Roughness"].default_value = 0.36
    if "Specular IOR Level" in bsdf.inputs:
        bsdf.inputs["Specular IOR Level"].default_value = 0.06
    if "Coat Weight" in bsdf.inputs:
        bsdf.inputs["Coat Weight"].default_value = 0.05
    bsdf.inputs["Emission Strength"].default_value = 1.65


def preload_eye_images():
    imgs = {}
    for k, cfg in STATE_VISUALS.items():
        img = bpy.data.images.load(cfg["eyes"], check_existing=True)
        img.colorspace_settings.name = "sRGB"
        imgs[k] = img
    return imgs


def set_vane_visual_state(state_name, eye_imgs):
    cfg = STATE_VISUALS[state_name]
    eyes_mat = bpy.data.materials["Vane_EyesScreen"]
    eyes_mat.node_tree.nodes["EyesTex"].image = eye_imgs[state_name]

    j_bsdf = bpy.data.materials["Vane_Jewel"].node_tree.nodes["Principled BSDF"]
    j_bsdf.inputs["Base Color"].default_value = (*cfg["jewel"], 1.0)
    j_bsdf.inputs["Emission Color"].default_value = (*cfg["color"], 1.0)

    t_bsdf = bpy.data.materials["Vane_ArmTip"].node_tree.nodes["Principled BSDF"]
    t_bsdf.inputs["Base Color"].default_value = (*cfg["color"], 1.0)
    t_bsdf.inputs["Emission Color"].default_value = (*cfg["color"], 1.0)

    tip_light = bpy.data.objects["Vane_TipLight"]
    tip_light.data.color = cfg["color"]
    tip_light.data.energy = cfg["energy"]

    visor_light = bpy.data.objects["Vane_VisorBounce"]
    visor_light.data.color = cfg["color"]
    visor_light.data.energy = cfg["energy"] * 0.35


def aim_camera(cam, pos, target, lens=50.0, fstop=2.2, focus_pt=None, roll_deg=0.0):
    cam.location = Vector(pos)
    direction = Vector(target) - cam.location
    quat = direction.to_track_quat("-Z", "Y")
    eul = quat.to_euler()
    # Apply camera roll around local viewing axis
    if abs(roll_deg) > 1e-4:
        from mathutils import Matrix
        rot_m = quat.to_matrix() @ Matrix.Rotation(math.radians(roll_deg), 3, "Z")
        cam.rotation_euler = rot_m.to_euler()
    else:
        cam.rotation_euler = eul
    cam.data.lens = lens
    cam.data.dof.use_dof = True
    cam.data.dof.aperture_fstop = fstop
    focus_obj = bpy.data.objects["Cam_FocusTarget"]
    focus_obj.location = Vector(focus_pt if focus_pt is not None else target)


def evaluate_frame(f, eye_imgs):
    """Evaluate exact 3D pose of Vane, MacBook camera, DOF, and state at 1-based frame f (1..1020)."""
    vane = bpy.data.objects["Vane_Root"]
    crown = bpy.data.objects["Vane_Crown_Pivot"]
    arm = bpy.data.objects["Vane_Arm_Pivot"]
    cam = bpy.data.objects["Hero_Cam"]

    # Default Vane rest pose
    vane_loc = Vector((0.0, 0.0, 0.0))
    vane_rot_z = 0.0
    vane_scale = Vector((1.0, 1.0, 1.0))
    arm_deg = 74.0
    dial_deg = 0.0
    state = "pass"

    right, up, fwd = screen_world_axes()
    scr_center = screen_world_point(0.0, 0.0)

    # ---- SHOT 1 (f 1..120, 0:00..0:04): Moody Wide Dolly-In on Chaotic MacBook Pro ----
    if f <= 120:
        t = ease_in_out((f - 1) / 119.0)
        vane_loc = Vector((-4.5, 0.0, 0.0))  # off-screen before drop-in
        c0 = scr_center + fwd * 8.6 - right * 2.4 + up * 1.15
        c1 = scr_center + fwd * 6.8 - right * 1.0 + up * 0.50
        aim_camera(cam, lerp_vec(c0, c1, t), scr_center + Vector((0.0, 0.0, -0.15)), lens=42.0, fstop=2.4, focus_pt=scr_center)

    # ---- SHOT 2 (f 121..240, 0:04..0:08): Vane Drops In + Turns to Screen + Spots 1.42 TiB Risk ----
    elif f <= 240:
        sf = f - 121  # 0..119
        # Springy drop-in (frames 0..28)
        if sf < 16:
            p = sf / 16.0
            vane_loc.z = 2.6 * (1.0 - p * p)
        elif sf < 28:
            # Soft rubber bounce + micro squash
            p = (sf - 16) / 12.0
            bounce = math.sin(p * math.pi) * 0.22
            vane_loc.z = bounce
            sq = 1.0 - math.sin(p * math.pi) * 0.04
            vane_scale = Vector((1.0 / math.sqrt(sq), 1.0 / math.sqrt(sq), sq))

        # Glance right toward MacBook screen (frames 34..64)
        if sf >= 34:
            gt = ease_in_out((sf - 34) / 26.0)
            vane_rot_z = lerp(0.0, -math.radians(26.0), gt)

        # Spot the 1.42 TiB risk at sf=68 -> Amber Warn!
        if sf >= 68:
            state = "warn"
            wt = ease_out_cubic((sf - 68) / 22.0)
            arm_deg = lerp(74.0, 166.0, wt)
            dial_deg = lerp(0.0, 70.0, wt)

        # Smooth rack-focus camera glide on desk
        t = ease_in_out(sf / 119.0)
        c0 = Vector((-1.95, -7.8, 2.25))
        c1 = Vector((-1.35, -6.9, 1.95))
        look = lerp_vec(Vector((1.05, 0.35, 1.05)), Vector((0.65, 0.10, 1.08)), t)
        aim_camera(cam, lerp_vec(c0, c1, t), look, lens=52.0, fstop=2.0, focus_pt=Vector((0.05, -0.80, 1.12)))

    # ---- SHOT 3 (f 241..300, 0:08..0:10 — Bar 5 Quiet Breath -> 10.0s SLAM!) ----
    elif f <= 300:
        sf = f - 241  # 0..59
        t = ease_in_out(sf / 59.0)
        # Turn sharply back toward viewer!
        vane_rot_z = lerp(-math.radians(26.0), math.radians(6.0), ease_out_cubic(sf / 24.0))

        if sf < 22:
            state = "warn"
            arm_deg = 166.0
            dial_deg = 70.0
        elif sf < 44:
            # Eyes lock fierce crimson; arm cocks slightly upward in anticipation!
            state = "critical"
            ct = ease_in_out((sf - 22) / 22.0)
            arm_deg = lerp(166.0, 152.0, ct)
            dial_deg = lerp(70.0, 145.0, ct)
        else:
            # SLAM FLAT HORIZONTAL right onto frame 300 (10.00s drop!) with spring overshoot!
            state = "critical"
            dial_deg = 145.0
            st = (sf - 44) / 15.0  # 0..1
            if st < 0.55:
                arm_deg = lerp(152.0, 184.5, ease_in_cubic(st / 0.55))
            else:
                bt = (st - 0.55) / 0.45
                arm_deg = 180.0 + math.cos(bt * math.pi * 1.5) * 4.5 * (1.0 - bt)
            # Tiny camera micro-jolt on impact
            if st >= 0.55:
                vane_loc.z = math.sin(((st - 0.55) / 0.45) * math.pi) * 0.03

        c0 = Vector((-0.75, -5.25, 1.52))
        c1 = Vector((-0.45, -4.55, 1.38))
        aim_camera(cam, lerp_vec(c0, c1, t), Vector((0.05, -0.45, 1.15)), lens=64.0, fstop=1.8, focus_pt=Vector((0.05, -0.82, 1.12)))

    # ---- SHOT 4 (f 301..420, 0:10..0:14 — DROP! xf cost Macro Dutch-Tilt) ----
    elif f <= 420:
        sf = f - 301
        t = ease_in_out(sf / 119.0)
        state = "critical"
        arm_deg = 180.0
        dial_deg = 145.0

        # Full legible Dutch-tilt angle gliding left -> right across xf cost report!
        p0 = screen_world_point(-0.08, 0.05)
        p1 = screen_world_point(0.06, -0.04)
        look = lerp_vec(p0, p1, t)
        c0 = p0 + fwd * 6.4 - right * 1.55 - up * 0.15
        c1 = p1 + fwd * 5.7 + right * 0.85 + up * 0.10
        aim_camera(cam, lerp_vec(c0, c1, t), look, lens=44.0, fstop=2.8, focus_pt=look, roll_deg=lerp(-5.0, -2.5, t))

    # ---- SHOT 5 (f 421..540, 0:14..0:18 — xf check PR Comment & Inline Notes) ----
    elif f <= 540:
        sf = f - 421
        t = ease_in_out(sf / 119.0)
        state = "critical"
        arm_deg = 180.0
        dial_deg = 145.0

        # Opposite-angle sweep showing full PR impact table + inline diff notes
        p0 = screen_world_point(0.05, 0.08)
        p1 = screen_world_point(-0.04, -0.08)
        look = lerp_vec(p0, p1, t)
        c0 = p0 + fwd * 6.5 + right * 1.45 + up * 0.25
        c1 = p1 + fwd * 5.8 - right * 0.75 - up * 0.10
        aim_camera(cam, lerp_vec(c0, c1, t), look, lens=44.0, fstop=2.8, focus_pt=look, roll_deg=lerp(4.0, 1.5, t))

    # ---- SHOT 6 (f 541..660, 0:18..0:22 — Agent JSON + Human Grill Over-the-Shoulder) ----
    elif f <= 660:
        sf = f - 541
        t = ease_in_out(sf / 119.0)
        state = "warn" if sf < 76 else "pass"
        arm_deg = 166.0 if sf < 76 else lerp(166.0, 120.0, ease_out_cubic((sf - 76) / 30.0))
        dial_deg = 70.0
        vane_rot_z = -math.radians(24.0)

        # Crisp full view of JSON + a/b/c grill with slow dolly-in
        p0 = screen_world_point(0.0, 0.02)
        p1 = screen_world_point(0.0, -0.05)
        look = lerp_vec(p0, p1, t)
        c0 = p0 + fwd * 6.8 - right * 1.2 + up * 0.20
        c1 = p1 + fwd * 5.8 - right * 0.3 + up * 0.05
        aim_camera(cam, lerp_vec(c0, c1, t), look, lens=44.0, fstop=2.8, focus_pt=look, roll_deg=-2.0)

    # ---- SHOT 7 (f 661..780, 0:22..0:26 — xf web Live Fix & Dry-Run Byte Drop!) ----
    elif f <= 780:
        sf = f - 661
        t = ease_in_out(sf / 119.0)
        state = "warn" if sf < 62 else "pass"
        arm_deg = 166.0 if sf < 62 else lerp(166.0, 74.0, ease_out_cubic((sf - 62) / 28.0))
        dial_deg = 70.0 if sf < 62 else lerp(70.0, 0.0, ease_out_cubic((sf - 62) / 28.0))

        # Pan cleanly across xf web split-pane from SQLX editor -> green Actions dry-run card!
        p0 = screen_world_point(-0.14, 0.0)
        p1 = screen_world_point(0.14, 0.04)
        look = lerp_vec(p0, p1, t)
        c0 = p0 + fwd * 6.0 - right * 0.85
        c1 = p1 + fwd * 5.5 + right * 0.85
        aim_camera(cam, lerp_vec(c0, c1, t), look, lens=46.0, fstop=2.8, focus_pt=look, roll_deg=lerp(-2.5, 2.0, t))

    # ---- SHOT 8A (f 781..840, 0:26..0:28 — Gate Flips Green + Vane Upright Snap & Hop!) ----
    elif f <= 840:
        sf = f - 781  # 0..59
        state = "pass"
        dial_deg = 0.0
        # Barrier arm snaps briskly upright from horizontal (180 -> 64 overshoot -> 74) + joyful hop!
        st = min(1.0, sf / 18.0)
        if st < 0.65:
            arm_deg = lerp(180.0, 64.0, ease_out_cubic(st / 0.65))
        else:
            bt = (st - 0.65) / 0.35
            arm_deg = 74.0 - math.cos(bt * math.pi * 1.5) * 10.0 * (1.0 - bt)

        if 6 <= sf <= 28:
            ht = (sf - 6) / 22.0
            vane_loc.z = math.sin(ht * math.pi) * 0.36
            vane_rot_z = math.sin(ht * math.pi * 2.0) * math.radians(10.0)

        t = ease_in_out(sf / 59.0)
        c0 = Vector((-1.65, -7.1, 2.02))
        c1 = Vector((-1.25, -6.5, 1.88))
        aim_camera(cam, lerp_vec(c0, c1, t), Vector((0.80, 0.20, 1.06)), lens=50.0, fstop=2.0, focus_pt=Vector((0.05, -0.80, 1.12)))

    # ---- SHOT 8B (f 841..900, 0:28..0:30 — Animated Benchmark Ledger Receipt) ----
    elif f <= 900:
        sf = f - 841  # 0..59
        t = ease_in_out(sf / 59.0)
        state = "pass"
        arm_deg = 74.0
        p0 = screen_world_point(0.0, 0.0)
        c0 = p0 + fwd * 6.8 - right * 0.9 + up * 0.15
        c1 = p0 + fwd * 5.9 + right * 0.3 + up * 0.05
        aim_camera(cam, lerp_vec(c0, c1, t), p0, lens=44.0, fstop=3.2, focus_pt=p0, roll_deg=lerp(2.0, 0.0, t))

    # ---- SHOT 9 (f 901..1020, 0:30..0:34 — Hero Wide + Fast Push-In to xf Badge!) ----
    else:
        sf = f - 901  # 0..119
        state = "pass"
        arm_deg = 74.0 + math.sin(sf * 0.12) * 1.5
        vane_rot_z = math.radians(6.0)

        # First 45 frames: hero wide of happy Vane + MacBook blooming xf badge
        # Last 75 frames: accelerating smooth push straight into the center xf badge on screen!
        c_wide = Vector((-1.45, -7.35, 2.08))
        l_wide = Vector((1.15, 0.45, 1.12))
        c_zoom = scr_center + fwd * 1.85
        l_zoom = scr_center

        if sf < 42:
            t = ease_in_out(sf / 42.0)
            pos = lerp_vec(c_wide, Vector((-0.65, -6.4, 1.92)), t)
            look = lerp_vec(l_wide, Vector((1.65, 0.85, 1.25)), t)
            fpt = lerp_vec(Vector((0.05, -0.80, 1.12)), scr_center, t)
            aim_camera(cam, pos, look, lens=50.0, fstop=2.2, focus_pt=fpt)
        else:
            t = ease_in_cubic((sf - 42) / 77.0)
            pos = lerp_vec(Vector((-0.65, -6.4, 1.92)), c_zoom, t)
            look = lerp_vec(Vector((1.65, 0.85, 1.25)), l_zoom, t)
            aim_camera(cam, pos, look, lens=lerp(50.0, 68.0, t), fstop=lerp(2.2, 4.0, t), focus_pt=scr_center)

    # Apply transforms & visual state
    vane.location = vane_loc
    vane.rotation_euler = (0.0, 0.0, vane_rot_z)
    vane.scale = vane_scale
    arm.rotation_euler = (0.0, -math.radians(arm_deg), 0.0)
    crown.rotation_euler = (0.0, 0.0, math.radians(dial_deg))
    set_vane_visual_state(state, eye_imgs)


def configure_fast_cycles(opts):
    scene = bpy.context.scene
    scene.render.engine = "CYCLES"
    scene.cycles.samples = opts["samples"]
    scene.cycles.use_adaptive_sampling = True
    scene.cycles.adaptive_threshold = 0.04
    scene.cycles.use_denoising = True
    scene.cycles.denoiser = "OPENIMAGEDENOISE"
    scene.cycles.max_bounces = 5
    scene.cycles.diffuse_bounces = 2
    scene.cycles.glossy_bounces = 3
    scene.cycles.transmission_bounces = 4
    scene.render.use_persistent_data = True

    prefs = bpy.context.preferences.addons["cycles"].preferences
    try:
        prefs.compute_device_type = "METAL"
        prefs.get_devices()
        gpu = False
        for d in prefs.devices:
            if d.type == "METAL":
                d.use = True
                gpu = True
            else:
                d.use = False
        scene.cycles.device = "GPU" if gpu else "CPU"
    except Exception:
        scene.cycles.device = "CPU"

    scene.render.resolution_x = opts["w"]
    scene.render.resolution_y = opts["h"]
    scene.render.resolution_percentage = 100
    scene.render.fps = opts["fps"]
    scene.render.image_settings.file_format = "JPEG"
    scene.render.image_settings.quality = 95
    print(f"Render config: {scene.cycles.device}, {opts['w']}x{opts['h']}, {opts['samples']}spp, {opts['fps']}fps, frames {opts['start']}..{opts['end']} step {opts['step']}", flush=True)


def main():
    opts = parse_args()
    out_dir = os.path.join(LAUNCH_DIR, "out", opts["out_dir"])
    os.makedirs(out_dir, exist_ok=True)
    configure_fast_cycles(opts)
    setup_video_screen_texture()
    eye_imgs = preload_eye_images()

    scene = bpy.context.scene
    t_start = time.time()
    count = 0
    for idx in range(opts["start"], opts["end"] + 1, opts["step"]):
        # Map output frame (at opts['fps']) to canonical 30fps timeline (1..1020)
        f30 = max(1, min(1020, int(round((idx - 1) * (30.0 / opts["fps"]))) + 1))
        scene.frame_set(f30)
        evaluate_frame(f30, eye_imgs)
        out_path = os.path.join(out_dir, f"frame_{idx:04d}.jpg")
        scene.render.filepath = out_path
        bpy.ops.render.render(write_still=True)
        count += 1
        if count == 1 or count % 25 == 0 or idx == opts["end"]:
            elapsed = time.time() - t_start
            avg = elapsed / count
            rem = avg * (((opts["end"] - idx) // opts["step"]))
            print(f"[PROGRESS] frame {idx}/{opts['end']} (f30={f30}, {count} done) · avg {avg:.2f}s/f · est rem {rem/60:.1f}m", flush=True)


if __name__ == "__main__":
    main()
