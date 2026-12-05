#!/usr/bin/env python3
"""
v2 Cinematic 3D Choreography for xf's Launch Video (frames 1..818 @ 24fps = 0:00.00..0:34.083).
Synced to the exact measured downbeats of score-36s.wav (119.760 BPM, drop at 10.040s / f=242):
  - Vane in frame from Frame 1 (dynamic push-in + shallow DOF blurring refactor code behind him)
  - Damped harmonic spring physics on every barrier arm drop, slam, and upright snap
  - Zero flat 2D screenshot cuts: every UI shot is an oblique 3D MacBook Pro macro with
    visible Space Black aluminum edges, glossy bezel, backlit 3D keyboard keys, desk glow,
    emissive screen spill light, and Vane foreground bokeh
  - High anti-aliasing (Blackman-Harris 1.5, adaptive threshold 0.02, 4x supersampled stripes)
  - Blender 5.3 Compositor optical Bloom enabled in xf_studio.blend

Usage:
  blender --background launch-video/blender/xf_studio.blend \
          --python launch-video/blender/animate_film.py -- \
          [--start 1] [--end 818] [--samples 20] [--res 1280x720] [--out-dir frames_v2]
"""
import math
import os
import sys
import time
import bpy
from mathutils import Vector, Matrix

SCRIPT_DIR = os.path.dirname(os.path.abspath(__file__))
LAUNCH_DIR = os.path.abspath(os.path.join(SCRIPT_DIR, ".."))
TEX_DIR = os.path.join(SCRIPT_DIR, "textures")
SCREEN_MP4 = os.path.join(LAUNCH_DIR, "out", "macbook_screen_v4.mp4")

FPS = 24.0
TOTAL_FRAMES = 818  # 818 / 24 = 34.083s (exact music cutoff -> 46-frame EndCard = 36.000s)

STATE_VISUALS = {
    "pass": {
        "eyes": os.path.join(TEX_DIR, "eyes_pass.png"),
        "color": (0.14, 0.92, 0.28),
        "jewel": (0.01, 0.36, 0.08),
        "energy": 11.5,
    },
    "warn": {
        "eyes": os.path.join(TEX_DIR, "eyes_warn.png"),
        "color": (1.0, 0.48, 0.02),
        "jewel": (0.62, 0.24, 0.005),
        "energy": 15.0,
    },
    "critical": {
        "eyes": os.path.join(TEX_DIR, "eyes_critical.png"),
        "color": (1.0, 0.05, 0.04),
        "jewel": (0.58, 0.01, 0.01),
        "energy": 24.0,
    },
}


def parse_args():
    argv = sys.argv[sys.argv.index("--") + 1:] if "--" in sys.argv else []
    opts = {
        "start": 1,
        "end": TOTAL_FRAMES,
        "samples": 20,
        "w": 1280,
        "h": 720,
        "step": 1,
        "frames": None,
        "ranges": None,
        "out_dir": "frames_v3",
    }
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
        elif k == "--frames" and i + 1 < len(argv):
            opts["frames"] = [int(x.strip()) for x in argv[i + 1].split(",") if x.strip()]; i += 2
        elif k == "--ranges" and i + 1 < len(argv):
            rlist = []
            for part in argv[i + 1].split(","):
                part = part.strip()
                if "-" in part:
                    a, b = part.split("-", 1)
                    rlist.extend(range(int(a), int(b) + 1))
                elif part:
                    rlist.append(int(part))
            opts["ranges"] = rlist; i += 2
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


def spring_settle(start, target, t_sec, omega=18.0, zeta=0.38):
    """Analytical underdamped spring-damper response from start -> target at elapsed time t_sec >= 0.
    Produces crisp mechanical acceleration + authentic spring overshoot & settle!"""
    if t_sec <= 0.0:
        return start
    decay = math.exp(-zeta * omega * t_sec)
    if decay < 1e-4:
        return target
    wd = omega * math.sqrt(max(1e-6, 1.0 - zeta * zeta))
    # Continuous C1 start (zero initial velocity): x(0)=start, x'(0)=0
    response = 1.0 - decay * (math.cos(wd * t_sec) + (zeta * omega / wd) * math.sin(wd * t_sec))
    return start + (target - start) * response


def slam_bounce(target, impact_overshoot, t_sec, omega=26.0, zeta=0.28):
    """Post-impact damped bounce starting right at target with high downward velocity
    (so arm hits target dead-on t_sec=0, overshoots to target+impact_overshoot, and rings out!)."""
    if t_sec <= 0.0:
        return target
    decay = math.exp(-zeta * omega * t_sec)
    if decay < 1e-4:
        return target
    wd = omega * math.sqrt(max(1e-6, 1.0 - zeta * zeta))
    # Peak of exp(-z*w*t)*sin(wd*t) occurs at t_peak = atan(wd/(z*w))/wd
    t_peak = math.atan2(wd, zeta * omega) / wd
    peak_val = math.exp(-zeta * omega * t_peak) * math.sin(wd * t_peak)
    norm = decay * math.sin(wd * t_sec) / max(1e-5, peak_val)
    return target + impact_overshoot * norm


def screen_world_point(u, v):
    """Map normalized screen coords u in [-1,1] (left..right), v in [-1,1] (bottom..top)
    to world coordinates on the MacBook Pro screen."""
    scr = bpy.data.objects["MacBook_Screen"]
    local_pt = Vector((u * 0.5, v * 0.5, 0.0))
    return scr.matrix_world @ local_pt


def screen_world_axes():
    scr = bpy.data.objects["MacBook_Screen"]
    m3 = scr.matrix_world.to_3x3().normalized()
    right = (m3 @ Vector((1.0, 0.0, 0.0))).normalized()
    up = (m3 @ Vector((0.0, 1.0, 0.0))).normalized()
    fwd = (m3 @ Vector((0.0, 0.0, 1.0))).normalized()
    if fwd.y > 0:
        fwd = -fwd
    return right, up, fwd


def setup_video_screen_texture():
    mat = bpy.data.materials["MacBook_Screen"]
    nt = mat.node_tree
    tex = nt.nodes["ScreenTex"]
    img = bpy.data.images.load(SCREEN_MP4, check_existing=True)
    img.source = "MOVIE"
    img.colorspace_settings.name = "sRGB"
    tex.image = img
    tex.image_user.frame_duration = TOTAL_FRAMES
    tex.image_user.frame_start = 1
    tex.image_user.frame_offset = 0
    tex.image_user.use_auto_refresh = True
    tex.image_user.use_cyclic = False
    # Truly emissive Retina glass with silky anti-reflective sheen & optical bloom (never a flat pasted sticker!)
    bsdf = nt.nodes["Principled BSDF"]
    bsdf.inputs["Roughness"].default_value = 0.18
    if "Specular IOR Level" in bsdf.inputs:
        bsdf.inputs["Specular IOR Level"].default_value = 0.22
    if "Coat Weight" in bsdf.inputs:
        bsdf.inputs["Coat Weight"].default_value = 0.18
        bsdf.inputs["Coat Roughness"].default_value = 0.10
    bsdf.inputs["Emission Strength"].default_value = 2.15


def preload_eye_images():
    imgs = {}
    for k, cfg in STATE_VISUALS.items():
        img = bpy.data.images.load(cfg["eyes"], check_existing=True)
        img.colorspace_settings.name = "sRGB"
        imgs[k] = img
    return imgs


def set_vane_visual_state(state_name, eye_imgs, energy_mult=1.0):
    cfg = STATE_VISUALS[state_name]
    eyes_mat = bpy.data.materials["Vane_EyesScreen"]
    eyes_mat.node_tree.nodes["EyesTex"].image = eye_imgs[state_name]

    j_bsdf = bpy.data.materials["Vane_Jewel"].node_tree.nodes["Principled BSDF"]
    j_bsdf.inputs["Base Color"].default_value = (*cfg["jewel"], 1.0)
    j_bsdf.inputs["Emission Color"].default_value = (*cfg["color"], 1.0)

    t_bsdf = bpy.data.materials["Vane_ArmTip"].node_tree.nodes["Principled BSDF"]
    t_bsdf.inputs["Base Color"].default_value = (*cfg["color"], 1.0)
    t_bsdf.inputs["Emission Color"].default_value = (*cfg["color"], 1.0)
    t_bsdf.inputs["Emission Strength"].default_value = 3.2 * (0.7 + 0.3 * energy_mult)

    tip_light = bpy.data.objects["Vane_TipLight"]
    tip_light.data.color = cfg["color"]
    tip_light.data.energy = cfg["energy"] * energy_mult

    visor_light = bpy.data.objects["Vane_VisorBounce"]
    visor_light.data.color = cfg["color"]
    visor_light.data.energy = cfg["energy"] * 0.35 * energy_mult


def set_screen_spill(color, energy):
    spill = bpy.data.objects.get("Screen_SpillLight")
    if spill is not None:
        spill.data.color = color
        spill.data.energy = energy


def set_text_shot_mode(is_text_shot):
    """On the 4 text-heavy UI shots only: turn off bloom on text and dial back screen glare
    so typography is razor-sharp while keeping subtle ambient bezel/room spill.
    On all Vane & finale shots: restore full optical Bloom and glossy screen look."""
    scene = bpy.context.scene
    ng = getattr(scene, "compositing_node_group", None)
    if ng is not None:
        for node in ng.nodes:
            if node.bl_idname == "CompositorNodeGlare":
                node.inputs["Strength"].default_value = 0.0 if is_text_shot else 0.20
                node.inputs["Threshold"].default_value = 4.0 if is_text_shot else 1.18
    mat = bpy.data.materials.get("MacBook_Screen")
    if mat is not None and mat.node_tree:
        bsdf = mat.node_tree.nodes.get("Principled BSDF")
        if bsdf is not None:
            if is_text_shot:
                bsdf.inputs["Roughness"].default_value = 0.30
                if "Specular IOR Level" in bsdf.inputs:
                    bsdf.inputs["Specular IOR Level"].default_value = 0.05
                if "Coat Weight" in bsdf.inputs:
                    bsdf.inputs["Coat Weight"].default_value = 0.04
                bsdf.inputs["Emission Strength"].default_value = 1.55
            else:
                bsdf.inputs["Roughness"].default_value = 0.18
                if "Specular IOR Level" in bsdf.inputs:
                    bsdf.inputs["Specular IOR Level"].default_value = 0.22
                if "Coat Weight" in bsdf.inputs:
                    bsdf.inputs["Coat Weight"].default_value = 0.18
                bsdf.inputs["Emission Strength"].default_value = 2.15


def aim_camera(cam, pos, target, lens=50.0, fstop=2.2, focus_pt=None, roll_deg=0.0, use_dof=True):
    cam.location = Vector(pos)
    direction = Vector(target) - cam.location
    quat = direction.to_track_quat("-Z", "Y")
    if abs(roll_deg) > 1e-4:
        rot_m = quat.to_matrix() @ Matrix.Rotation(math.radians(roll_deg), 3, "Z")
        cam.rotation_euler = rot_m.to_euler()
    else:
        cam.rotation_euler = quat.to_euler()
    cam.data.lens = lens
    cam.data.dof.use_dof = use_dof
    cam.data.dof.aperture_fstop = fstop
    focus_obj = bpy.data.objects["Cam_FocusTarget"]
    focus_obj.location = Vector(focus_pt if focus_pt is not None else target)


def evaluate_frame(f, eye_imgs):
    """Evaluate exact 3D pose at 1-based 24fps frame f (1..818).
    Blender frame f displays Remotion frame (f - 1).
    Exact measured downbeats (119.760 BPM):
      f=1   (0.00s): Intro start — Vane in frame from Frame 1!
      f=49  (2.00s): First deep bass swell -> Vane glances toward risky PR diff
      f=97  (4.00s): Bar 3 downbeat -> Vane flips Amber + spring-bounced barrier drop
      f=146 (6.04s): Big sub-bass hit -> Cut to tight Vane macro, escalating to crimson
      f=194 (8.04s): Bar 5 quiet breath -> Arm cocks up in anticipation
      f=242 (10.04s): MASSIVE DROP -> Barrier SLAMS flat horizontal (180 deg) w/ spring bounce!
      f=266 (11.04s): Beat 3 -> Cut to oblique 3D MacBook macro (xf cost + Vane tip bokeh)
      f=338 (14.04s): Bar 8 downbeat -> Opposite oblique 3D MacBook macro (xf check PR #418)
      f=435 (18.08s): MID-BREAK DROP -> Over-the-shoulder Vane bokeh + Agent Fix Prompt
      f=531 (22.08s): Bar 12 downbeat -> Oblique 3D MacBook glide across xf web cost drop
      f=627 (26.08s): CLIMAX DOWNBEAT -> Vane Hero green gate snap (spring overshoot) + hop!
      f=675 (28.08s): Bar 15 downbeat -> Low heroic oblique 3D MacBook macro (Benchmarks)
      f=723 (30.08s): Bar 16 downbeat -> Hero Finale wide -> smooth push-in to xf badge
    """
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
    energy_mult = 1.0
    spill_col = (0.42, 0.78, 0.58)
    spill_energy = 26.0

    right, up, fwd = screen_world_axes()
    scr_center = screen_world_point(0.0, 0.0)

    # =========================================================================
    # SHOT 1A (f 1..96, 0:00.00..0:04.00): FACE-ON READABLE PR CREATION!
    # User types PR title, page shows "No cost or lineage gate yet", cursor glides
    # onto "Merge pull request" right as Bar 3 downbeat hits at 0:04!
    # =========================================================================
    if f <= 96:
        sf = f - 1  # 0..95
        t = ease_in_out(sf / 95.0)
        # Park Vane cleanly out of frame until his 0:04 pop-up!
        vane_loc = Vector((-6.0, 0.0, 0.0))
        spill_col = (0.58, 0.44, 0.42)
        spill_energy = 26.0

        p0 = screen_world_point(-0.015, 0.018)
        p1 = screen_world_point(0.012, 0.008)
        look = lerp_vec(p0, p1, t)
        c0 = p0 + fwd * 7.82 - right * 0.35 + up * 0.03
        c1 = p1 + fwd * 7.45 - right * 0.08 + up * 0.01
        aim_camera(cam, lerp_vec(c0, c1, t), look, lens=52.0, fstop=11.0, focus_pt=scr_center, roll_deg=lerp(-0.3, 0.0, t), use_dof=False)

    # =========================================================================
    # SHOT 1B (f 97..145, 0:04.00..0:06.00, Bar 3 downbeat): VANE POPS UP!
    # Vane springs up in front of the laptop on the 4.00s beat, lands on beat 2,
    # turns to inspect the PR, and flips skeptical Amber! Focus pulled onto screen!
    # =========================================================================
    elif f <= 145:
        sf = f - 97  # 0..48 (2.0s)
        t = ease_in_out(sf / 48.0)

        # Crisp elastic pop-up landing right on the beat (sf 0..18)
        if sf < 8:
            p = ease_out_cubic(sf / 8.0)
            vane_loc.z = lerp(-2.15, 0.28, p)
            sq = lerp(0.92, 1.05, p)
            vane_scale = Vector((1.0 / math.sqrt(sq), 1.0 / math.sqrt(sq), sq))
        elif sf < 14:
            p = ease_in_cubic((sf - 8) / 6.0)
            vane_loc.z = lerp(0.28, 0.0, p)
            sq = lerp(1.05, 0.94, p)
            vane_scale = Vector((1.0 / math.sqrt(sq), 1.0 / math.sqrt(sq), sq))
        elif sf < 22:
            t_land = (sf - 14) / FPS
            sq = 1.0 - 0.06 * math.exp(-t_land * 11.0) * math.cos(t_land * 34.0)
            vane_scale = Vector((1.0 / math.sqrt(sq), 1.0 / math.sqrt(sq), sq))

        # Swivel toward the laptop PR screen to inspect it (sf 15..30)
        if sf >= 15:
            gt = ease_in_out((sf - 15) / 15.0)
            vane_rot_z = lerp(0.0, -math.radians(26.0), gt)

        # Spot the missing gate & risky diff at sf=28 (5.17s) -> skeptical Amber!
        if sf >= 28:
            state = "warn"
            t_sec = (sf - 28) / FPS
            arm_deg = spring_settle(74.0, 158.0, t_sec, omega=18.0, zeta=0.35)
            dial_deg = spring_settle(0.0, 70.0, t_sec, omega=16.0, zeta=0.45)
            spill_col = (0.95, 0.56, 0.22)
            spill_energy = 32.0
        else:
            arm_deg = 74.0 + math.sin(sf * 0.22) * 2.0
            spill_col = (0.62, 0.44, 0.40)
            spill_energy = 26.0

        # Wide desk shot with focus pulled onto the laptop screen (f/5.6) so PR text is sharp!
        c0 = Vector((-1.95, -7.70, 2.18))
        c1 = Vector((-1.40, -6.85, 1.96))
        look = lerp_vec(Vector((0.92, 0.28, 1.08)), Vector((0.68, 0.14, 1.10)), t)
        aim_camera(
            cam,
            lerp_vec(c0, c1, t),
            look,
            lens=lerp(46.0, 50.0, t),
            fstop=5.6,
            focus_pt=scr_center,
        )

    # =========================================================================
    # SHOT 2 (f 146..241, 0:06.04..0:10.00, 6.03s sub-bass hit -> 10.04s DROP!):
    # Vane scans the PR, turns FIERCE CRIMSON, cocks arm during 8.04s quiet breath,
    # and SLAMS the barrier flat horizontal JUST BEFORE 10.040s (f=226..241) so
    # xf cost lands DEAD-ON the music drop at f=242!
    # =========================================================================
    elif f <= 241:
        sf = f - 146  # 0..95
        t = ease_in_out(sf / 95.0)
        # Scan PR first (sf 0..18), then whip fiercely toward viewer (sf 18..36)!
        if sf < 18:
            vane_rot_z = lerp(-math.radians(26.0), -math.radians(16.0), ease_in_out(sf / 18.0))
        else:
            vane_rot_z = lerp(-math.radians(16.0), math.radians(7.0), ease_out_cubic((sf - 18) / 20.0))

        shake_z = 0.0
        if f < 170:
            state = "warn"
            arm_deg = 158.0
            dial_deg = 70.0
            spill_col = (0.95, 0.52, 0.18)
            spill_energy = 30.0
        elif f < 194:
            # Eyes snap fierce crimson; crown dial locks to 145 deg!
            state = "critical"
            t_sec = (f - 170) / FPS
            arm_deg = 158.0
            dial_deg = spring_settle(70.0, 145.0, t_sec, omega=19.0, zeta=0.40)
            spill_col = (1.0, 0.18, 0.14)
            spill_energy = 34.0
        elif f < 217:
            # Bar 5 quiet breath (8.04s..9.00s): arm cocks upward in dramatic anticipation!
            state = "critical"
            dial_deg = 145.0
            ct = ease_in_out((f - 194) / 23.0)
            arm_deg = lerp(158.0, 134.0, ct)
            spill_col = (1.0, 0.14, 0.12)
            spill_energy = 28.0
        elif f < 226:
            # Rapid whip acceleration downward (f=217..225) hitting 180 deg dead-on f=226 (9.38s)!
            state = "critical"
            dial_deg = 145.0
            wt = (f - 217) / 9.0
            arm_deg = lerp(134.0, 180.0, ease_in_cubic(wt))
            spill_col = (1.0, 0.12, 0.10)
            spill_energy = 38.0
        else:
            # SLAM IMPACT (f=226..241, 9.38s..10.00s): damped spring bounce + chassis recoil + crimson flash!
            t_sec = (f - 226) / FPS
            state = "critical"
            dial_deg = 145.0
            arm_deg = slam_bounce(180.0, 7.2, t_sec, omega=28.0, zeta=0.26)
            flash = math.exp(-t_sec * 6.5)
            energy_mult = 1.0 + 1.15 * flash
            sq = 1.0 - 0.032 * math.exp(-t_sec * 10.0) * math.cos(t_sec * 34.0)
            vane_scale = Vector((1.0 / math.sqrt(sq), 1.0 / math.sqrt(sq), sq))
            shake_z = -0.055 * math.exp(-t_sec * 12.0) * math.sin(t_sec * 42.0)
            spill_col = (1.0, 0.12, 0.10)
            spill_energy = 44.0

        c0 = Vector((-0.82, -5.25, 1.54))
        c1 = Vector((-0.36, -4.22, 1.34))
        pos = lerp_vec(c0, c1, t) + Vector((0.0, 0.0, shake_z))
        aim_camera(
            cam,
            pos,
            Vector((0.05, -0.45, 1.14)),
            lens=lerp(62.0, 68.0, t),
            fstop=1.8,
            focus_pt=Vector((0.05, -0.82, 1.12)),
        )

    # =========================================================================
    # SHOT 3 (f 242..337, 10.04s..14.00s): LANDS DEAD-ON THE 10.040s DROP!
    # Pushed in ~12% closer than v3 (lens=52mm), near face-on, zero DOF/bloom on text!
    # =========================================================================
    elif f <= 337:
        sf = f - 242  # 0..95 (full 4.00s right on the drop!)
        t = ease_in_out(sf / 95.0)
        state = "critical"
        arm_deg = 180.0
        dial_deg = 145.0
        vane_rot_z = -math.radians(10.0)
        spill_col = (1.0, 0.22, 0.16)
        spill_energy = 38.0

        p0 = screen_world_point(-0.012, 0.015)
        p1 = screen_world_point(0.012, 0.008)
        look = lerp_vec(p0, p1, t)
        c0 = p0 + fwd * 7.72 - right * 0.35 + up * 0.03
        c1 = p1 + fwd * 7.42 - right * 0.08 + up * 0.01
        aim_camera(cam, lerp_vec(c0, c1, t), look, lens=52.0, fstop=11.0, focus_pt=scr_center, roll_deg=lerp(-0.3, 0.0, t), use_dof=False)

    # =========================================================================
    # SHOT 4 (f 338..434, 14.04s..18.04s, Bar 8): PUSHED-IN FACE-ON (xf check)
    # =========================================================================
    elif f <= 434:
        sf = f - 338  # 0..96
        t = ease_in_out(sf / 96.0)
        state = "critical"
        arm_deg = 180.0
        dial_deg = 145.0
        spill_col = (1.0, 0.24, 0.18)
        spill_energy = 36.0

        p0 = screen_world_point(0.012, 0.015)
        p1 = screen_world_point(-0.012, 0.008)
        look = lerp_vec(p0, p1, t)
        c0 = p0 + fwd * 7.72 + right * 0.35 + up * 0.03
        c1 = p1 + fwd * 7.42 + right * 0.08 + up * 0.01
        aim_camera(cam, lerp_vec(c0, c1, t), look, lens=52.0, fstop=11.0, focus_pt=scr_center, roll_deg=lerp(0.3, 0.0, t), use_dof=False)

    # =========================================================================
    # SHOT 5 (f 435..530, 18.08s..22.04s, MID-BREAK DROP): PUSHED-IN FACE-ON (Fix Prompt)
    # =========================================================================
    elif f <= 530:
        sf = f - 435  # 0..95
        t = ease_in_out(sf / 95.0)
        if sf < 56:
            state = "warn"
            arm_deg = 166.0
            dial_deg = 70.0
            spill_col = (0.95, 0.56, 0.22)
            spill_energy = 32.0
        else:
            state = "pass"
            t_sec = (sf - 56) / FPS
            arm_deg = spring_settle(166.0, 118.0, t_sec, omega=15.0, zeta=0.45)
            dial_deg = spring_settle(70.0, 20.0, t_sec, omega=15.0, zeta=0.50)
            spill_col = (0.30, 0.90, 0.48)
            spill_energy = 38.0
        vane_rot_z = -math.radians(32.0)

        p0 = screen_world_point(-0.010, 0.012)
        p1 = screen_world_point(0.010, 0.008)
        look = lerp_vec(p0, p1, t)
        c0 = p0 + fwd * 7.55 - right * 0.30 + up * 0.02
        c1 = p1 + fwd * 7.22 - right * 0.06 + up * 0.01
        aim_camera(cam, lerp_vec(c0, c1, t), look, lens=52.0, fstop=11.0, focus_pt=scr_center, roll_deg=lerp(-0.25, 0.0, t), use_dof=False)

    # =========================================================================
    # SHOT 6 (f 531..626, 22.08s..26.04s, Bar 12): PUSHED-IN FACE-ON (xf web)
    # =========================================================================
    elif f <= 626:
        sf = f - 531  # 0..95
        t = ease_in_out(sf / 95.0)
        if sf < 44:
            state = "warn"
            arm_deg = 166.0
            dial_deg = 70.0
            spill_col = (0.98, 0.62, 0.18)
            spill_energy = 34.0
        else:
            state = "pass"
            t_sec = (sf - 44) / FPS
            arm_deg = spring_settle(166.0, 74.0, t_sec, omega=17.0, zeta=0.38)
            dial_deg = spring_settle(70.0, 0.0, t_sec, omega=16.0, zeta=0.45)
            gt = ease_out_cubic(min(1.0, (sf - 44) / 14.0))
            spill_col = (lerp(0.98, 0.24, gt), lerp(0.62, 0.94, gt), lerp(0.18, 0.44, gt))
            spill_energy = lerp(34.0, 44.0, gt)

        p0 = screen_world_point(-0.014, 0.012)
        p1 = screen_world_point(0.014, 0.008)
        look = lerp_vec(p0, p1, t)
        c0 = p0 + fwd * 7.82 - right * 0.28 + up * 0.02
        c1 = p1 + fwd * 7.52 + right * 0.22 + up * 0.01
        aim_camera(cam, lerp_vec(c0, c1, t), look, lens=52.0, fstop=11.0, focus_pt=scr_center, roll_deg=lerp(-0.25, 0.2, t), use_dof=False)

    # =========================================================================
    # SHOT 7 (f 627..674, 26.08s..28.04s, CLIMAX DOWNBEAT!): VANE GREEN GATE SNAP & HOP!
    # Barrier arm snaps briskly upright (180 -> 58 -> 79 -> 74) with spring physics + joyful hop!
    # =========================================================================
    elif f <= 674:
        sf = f - 627  # 0..47
        t_sec = sf / FPS
        state = "pass"
        dial_deg = 0.0
        spill_col = (0.20, 0.96, 0.42)
        spill_energy = 46.0

        # Energetic underdamped spring snap upright right on the 26.08s Climax Downbeat!
        arm_deg = spring_settle(180.0, 74.0, t_sec, omega=22.0, zeta=0.30)

        # Joyful celebratory hop & happy wiggle!
        if 4 <= sf <= 22:
            ht = (sf - 4) / 18.0
            vane_loc.z = math.sin(ht * math.pi) * 0.38
            vane_rot_z = math.sin(ht * math.pi * 2.0) * math.radians(11.0)
            # Subtle stretch at jump apex, soft rubber squash on landing
            sq = 1.0 + math.sin(ht * math.pi) * 0.045
            vane_scale = Vector((1.0 / math.sqrt(sq), 1.0 / math.sqrt(sq), sq))
        elif 22 < sf <= 30:
            lt = (sf - 22) / 8.0
            sq = 1.0 - math.sin(lt * math.pi) * 0.045
            vane_scale = Vector((1.0 / math.sqrt(sq), 1.0 / math.sqrt(sq), sq))

        t = ease_in_out(sf / 47.0)
        c0 = Vector((-1.90, -8.25, 2.26))
        c1 = Vector((-1.40, -7.55, 2.10))
        # Pull focus onto the laptop screen (f/5.6) so "All pre-merge gates passed" is razor-sharp!
        aim_camera(
            cam,
            lerp_vec(c0, c1, t),
            Vector((0.82, 0.20, 1.18)),
            lens=45.0,
            fstop=5.6,
            focus_pt=scr_center,
        )

    # =========================================================================
    # SHOT 8 (f 675..722, 28.08s..30.04s, Bar 15): OBLIQUE 3D MACRO (Benchmarks)
    # Low heroic ~22 deg oblique angle showing glossy bezel, green-lit keyboard & desk!
    # =========================================================================
    elif f <= 722:
        sf = f - 675  # 0..47
        t = ease_in_out(sf / 47.0)
        state = "pass"
        arm_deg = 74.0
        spill_col = (0.24, 0.92, 0.48)
        spill_energy = 42.0

        p0 = screen_world_point(-0.04, -0.10)
        p1 = screen_world_point(0.03, -0.08)
        look = lerp_vec(p0, p1, t)
        c0 = p0 + fwd * 7.35 - right * 2.85 - up * 0.28
        c1 = p1 + fwd * 6.70 - right * 1.95 - up * 0.14
        aim_camera(cam, lerp_vec(c0, c1, t), look, lens=40.0, fstop=2.8, focus_pt=scr_center, roll_deg=lerp(-2.2, -0.8, t))

    # =========================================================================
    # SHOT 9 (f 723..818, 30.08s..34.04s, Bars 16-17): HERO FINALE + PUSH TO xf BADGE!
    # Wide hero of happy Vane + glowing #1a7f37 xf mark, accelerating smoothly into
    # the blooming xf emblem right onto the 34.09s music cutoff -> 1080p End Card!
    # =========================================================================
    else:
        sf = f - 723  # 0..95
        state = "pass"
        arm_deg = 74.0 + math.sin(sf * 0.14) * 1.8
        vane_rot_z = math.radians(6.0)
        spill_col = (0.18, 0.96, 0.40)
        spill_energy = 50.0

        c_wide = Vector((-1.75, -8.30, 2.20))
        l_wide = Vector((1.05, 0.40, 1.06))
        c_mid = Vector((-0.65, -6.50, 1.92))
        l_mid = Vector((1.75, 0.90, 1.25))
        c_zoom = scr_center + fwd * 1.85
        l_zoom = scr_center

        if sf < 36:
            t = ease_in_out(sf / 36.0)
            pos = lerp_vec(c_wide, c_mid, t)
            look = lerp_vec(l_wide, l_mid, t)
            # Keep focus on laptop screen (f/5.6) so xf.dataformtools.com is tack-sharp!
            aim_camera(cam, pos, look, lens=lerp(45.0, 50.0, t), fstop=5.6, focus_pt=scr_center)
        else:
            t = ease_in_cubic((sf - 36) / 59.0)
            pos = lerp_vec(c_mid, c_zoom, t)
            look = lerp_vec(l_mid, l_zoom, t)
            aim_camera(cam, pos, look, lens=lerp(50.0, 68.0, t), fstop=5.6, focus_pt=scr_center)

    # Apply transforms & visual state
    vane.location = vane_loc
    vane.rotation_euler = (0.0, 0.0, vane_rot_z)
    vane.scale = vane_scale
    arm.rotation_euler = (0.0, -math.radians(arm_deg), 0.0)
    crown.rotation_euler = (0.0, 0.0, math.radians(dial_deg))
    set_vane_visual_state(state, eye_imgs, energy_mult=energy_mult)
    set_screen_spill(spill_col, spill_energy)
    set_text_shot_mode((f <= 96) or (242 <= f <= 626))


def configure_v2_cycles(opts):
    scene = bpy.context.scene
    scene.render.engine = "CYCLES"
    scene.cycles.samples = opts["samples"]
    scene.cycles.use_adaptive_sampling = True
    scene.cycles.adaptive_threshold = 0.02
    scene.cycles.use_denoising = True
    scene.cycles.denoiser = "OPENIMAGEDENOISE"
    scene.cycles.pixel_filter_type = "BLACKMAN_HARRIS"
    scene.cycles.filter_width = 1.5
    scene.cycles.max_bounces = 6
    scene.cycles.diffuse_bounces = 3
    scene.cycles.glossy_bounces = 4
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
    scene.render.fps = int(FPS)
    scene.render.image_settings.file_format = "JPEG"
    scene.render.image_settings.quality = 96
    print(
        f"v2 Render config: {scene.cycles.device}, {opts['w']}x{opts['h']}, "
        f"{opts['samples']}spp (adaptive 0.02, Blackman-Harris 1.5), {int(FPS)}fps",
        flush=True,
    )


def main():
    opts = parse_args()
    out_dir = os.path.join(LAUNCH_DIR, "out", opts["out_dir"])
    os.makedirs(out_dir, exist_ok=True)
    configure_v2_cycles(opts)
    setup_video_screen_texture()
    eye_imgs = preload_eye_images()

    scene = bpy.context.scene
    if opts["frames"]:
        frame_list = opts["frames"]
    elif opts["ranges"]:
        frame_list = opts["ranges"]
    else:
        frame_list = list(range(opts["start"], opts["end"] + 1, opts["step"]))
    total = len(frame_list)
    t_start = time.time()

    for idx_i, f in enumerate(frame_list, start=1):
        scene.frame_set(f)
        evaluate_frame(f, eye_imgs)
        out_path = os.path.join(out_dir, f"frame_{f:04d}.jpg")
        scene.render.filepath = out_path
        bpy.ops.render.render(write_still=True)
        if idx_i == 1 or idx_i % 25 == 0 or idx_i == total:
            elapsed = time.time() - t_start
            avg = elapsed / idx_i
            rem = avg * (total - idx_i)
            print(
                f"[PROGRESS] frame {f}/{TOTAL_FRAMES} ({idx_i}/{total} done) "
                f"· avg {avg:.2f}s/f · est rem {rem/60:.1f}m",
                flush=True,
            )


if __name__ == "__main__":
    main()
