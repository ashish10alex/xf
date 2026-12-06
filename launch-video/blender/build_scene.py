#!/usr/bin/env python3
"""
Build the photoreal Blender 5.3.0 Cycles scene for xf's launch video:
- Hero mascot: Vane (V1 Refined — chubby matte-obsidian dome, chamfered brushed-brass
  octagonal plinth with #1a7f37 forest-green enamel inset, curved smoked-glass visor,
  diamond-knurled brass crown + emerald/amber/crimson cabochon jewel, right-mounted
  knurled brass hinge + diagonal-striped railway barrier arm with glowing frosted tip)
- Space Black MacBook Pro 16" on a dark slate/obsidian studio desk
- Out-of-focus studio blinds backdrop & dramatic cinema rim lighting
- Renders Pass, Warn, and Critical Cycles preview stills to verify craft before animation.
"""
import math
import os
import sys
import bpy
import bmesh
from mathutils import Vector, Euler

SCRIPT_DIR = os.path.dirname(os.path.abspath(__file__))
REPO_ROOT = os.path.abspath(os.path.join(SCRIPT_DIR, "..", ".."))
TEX_DIR = os.path.join(SCRIPT_DIR, "textures")
PREV_DIR = os.path.join(SCRIPT_DIR, "previews")
os.makedirs(PREV_DIR, exist_ok=True)

STATE_CONFIGS = {
    "pass": {
        "eyes_tex": os.path.join(TEX_DIR, "eyes_pass.png"),
        "color": (0.14, 0.92, 0.28),
        "jewel_col": (0.01, 0.36, 0.08),
        "arm_deg": 74.0,     # upright leaning gently right like V1 Refined hero
        "dial_deg": 0.0,
        "light_energy": 10.0,
    },
    "warn": {
        "eyes_tex": os.path.join(TEX_DIR, "eyes_warn.png"),
        "color": (1.0, 0.48, 0.02),
        "jewel_col": (0.62, 0.24, 0.005),
        "arm_deg": 166.0,    # swung across front belly at diagonal caution angle
        "dial_deg": 70.0,
        "light_energy": 13.0,
    },
    "critical": {
        "eyes_tex": os.path.join(TEX_DIR, "eyes_critical.png"),
        "color": (1.0, 0.05, 0.04),
        "jewel_col": (0.58, 0.01, 0.01),
        "arm_deg": 180.0,    # slammed dead-flat horizontal across front
        "dial_deg": 145.0,
        "light_energy": 20.0,
    },
}


def clear_scene():
    bpy.ops.wm.read_factory_settings(use_empty=True)


def setup_render(samples=64, width=1280, height=720):
    scene = bpy.context.scene
    scene.render.engine = "CYCLES"
    scene.cycles.samples = samples
    scene.cycles.use_adaptive_sampling = True
    scene.cycles.adaptive_threshold = 0.02
    scene.cycles.use_denoising = True
    scene.cycles.denoiser = "OPENIMAGEDENOISE"
    scene.cycles.max_bounces = 8
    scene.cycles.diffuse_bounces = 4
    scene.cycles.glossy_bounces = 4
    scene.cycles.transmission_bounces = 6

    # Try Apple Metal GPU automatically; fall back cleanly to CPU inside sandbox
    prefs = bpy.context.preferences.addons["cycles"].preferences
    try:
        prefs.compute_device_type = "METAL"
        prefs.get_devices()
        gpu_found = False
        for d in prefs.devices:
            if d.type == "METAL":
                d.use = True
                gpu_found = True
            else:
                d.use = False
        scene.cycles.device = "GPU" if gpu_found else "CPU"
    except Exception:
        scene.cycles.device = "CPU"

    scene.render.resolution_x = width
    scene.render.resolution_y = height
    scene.render.resolution_percentage = 100
    scene.render.image_settings.file_format = "PNG"

    # Cinema AgX color management + razor-sharp Blackman-Harris AA filter
    scene.cycles.pixel_filter_type = "BLACKMAN_HARRIS"
    scene.cycles.filter_width = 1.5
    scene.view_settings.view_transform = "AgX"
    try:
        scene.view_settings.look = "AgX - Medium High Contrast"
    except Exception:
        pass
    scene.view_settings.exposure = 0.12

    # Subtle optical Bloom in Blender 5.3 Compositor so the MacBook screen,
    # Vane's eyes, cabochon jewel, and LED tip breathe real light into the room!
    ng = bpy.data.node_groups.new("Studio_Compositor", "CompositorNodeTree")
    ng.interface.new_socket(name="Image", in_out="OUTPUT", socket_type="NodeSocketColor")
    rl = ng.nodes.new("CompositorNodeRLayers")
    glare = ng.nodes.new("CompositorNodeGlare")
    glare.inputs["Type"].default_value = "Bloom"
    glare.inputs["Quality"].default_value = "High"
    glare.inputs["Threshold"].default_value = 1.18
    glare.inputs["Smoothness"].default_value = 0.25
    glare.inputs["Strength"].default_value = 0.20
    glare.inputs["Size"].default_value = 0.58
    out_node = ng.nodes.new("NodeGroupOutput")
    ng.links.new(rl.outputs["Image"], glare.inputs["Image"])
    ng.links.new(glare.outputs["Image"], out_node.inputs["Image"])
    scene.compositing_node_group = ng


def load_image(path, colorspace="sRGB"):
    img = bpy.data.images.load(path, check_existing=True)
    img.colorspace_settings.name = colorspace
    return img


def make_materials():
    mats = {}

    # 1. Matte Bead-Blasted Obsidian Aluminum (Vane Body — deep velvet obsidian matching V1 Refined!)
    m = bpy.data.materials.new("Vane_Obsidian")
    m.use_nodes = True
    nt = m.node_tree
    bsdf = nt.nodes["Principled BSDF"]
    bsdf.inputs["Base Color"].default_value = (0.007, 0.009, 0.009, 1.0)
    bsdf.inputs["Metallic"].default_value = 0.14
    bsdf.inputs["Roughness"].default_value = 0.44
    if "Coat Weight" in bsdf.inputs:
        bsdf.inputs["Coat Weight"].default_value = 0.06
        bsdf.inputs["Coat Roughness"].default_value = 0.36
    noise = nt.nodes.new("ShaderNodeTexNoise")
    noise.inputs["Scale"].default_value = 420.0
    noise.inputs["Detail"].default_value = 8.0
    bump = nt.nodes.new("ShaderNodeBump")
    bump.inputs["Strength"].default_value = 0.035
    bump.inputs["Distance"].default_value = 0.002
    nt.links.new(noise.outputs["Fac"], bump.inputs["Height"])
    nt.links.new(bump.outputs["Normal"], bsdf.inputs["Normal"])
    mats["obsidian"] = m

    # 2. Chamfered Brushed Brass (Plinth & Caps)
    m = bpy.data.materials.new("Vane_BrushedBrass")
    m.use_nodes = True
    nt = m.node_tree
    bsdf = nt.nodes["Principled BSDF"]
    bsdf.inputs["Base Color"].default_value = (0.58, 0.44, 0.21, 1.0)
    bsdf.inputs["Metallic"].default_value = 0.96
    tex_coord = nt.nodes.new("ShaderNodeTexCoord")
    mapping = nt.nodes.new("ShaderNodeMapping")
    mapping.inputs["Scale"].default_value = (2.0, 2.0, 2.0)
    tex = nt.nodes.new("ShaderNodeTexImage")
    tex.image = load_image(os.path.join(TEX_DIR, "brushed_metal.png"), "Non-Color")
    tex.projection = "BOX"
    tex.projection_blend = 0.15
    ramp = nt.nodes.new("ShaderNodeMapRange")
    ramp.inputs["To Min"].default_value = 0.18
    ramp.inputs["To Max"].default_value = 0.34
    bump = nt.nodes.new("ShaderNodeBump")
    bump.inputs["Strength"].default_value = 0.045
    bump.inputs["Distance"].default_value = 0.002
    nt.links.new(tex_coord.outputs["Object"], mapping.inputs["Vector"])
    nt.links.new(mapping.outputs["Vector"], tex.inputs["Vector"])
    nt.links.new(tex.outputs["Color"], ramp.inputs["Value"])
    nt.links.new(ramp.outputs["Result"], bsdf.inputs["Roughness"])
    nt.links.new(tex.outputs["Color"], bump.inputs["Height"])
    nt.links.new(bump.outputs["Normal"], bsdf.inputs["Normal"])
    mats["brass"] = m

    # 3. Diamond-Knurled Brushed Brass (Crown Dial & Arm Hinge Drum)
    m = bpy.data.materials.new("Vane_KnurledBrass")
    m.use_nodes = True
    nt = m.node_tree
    bsdf = nt.nodes["Principled BSDF"]
    bsdf.inputs["Base Color"].default_value = (0.60, 0.45, 0.20, 1.0)
    bsdf.inputs["Metallic"].default_value = 0.97
    bsdf.inputs["Roughness"].default_value = 0.28
    tex = nt.nodes.new("ShaderNodeTexImage")
    tex.image = load_image(os.path.join(TEX_DIR, "knurl_bump.png"), "Non-Color")
    bump = nt.nodes.new("ShaderNodeBump")
    bump.inputs["Strength"].default_value = 0.55
    bump.inputs["Distance"].default_value = 0.015
    nt.links.new(tex.outputs["Color"], bump.inputs["Height"])
    nt.links.new(bump.outputs["Normal"], bsdf.inputs["Normal"])
    mats["knurled_brass"] = m

    # 4. Forest Green xf Enamel Inset (#1a7f37)
    m = bpy.data.materials.new("Vane_XfGreenEnamel")
    m.use_nodes = True
    bsdf = m.node_tree.nodes["Principled BSDF"]
    bsdf.inputs["Base Color"].default_value = (0.015, 0.20, 0.045, 1.0)
    bsdf.inputs["Metallic"].default_value = 0.05
    bsdf.inputs["Roughness"].default_value = 0.16
    if "Coat Weight" in bsdf.inputs:
        bsdf.inputs["Coat Weight"].default_value = 0.8
        bsdf.inputs["Coat Roughness"].default_value = 0.06
    mats["xf_green"] = m

    # 5. Matte Black Silicone Rubber Pad
    m = bpy.data.materials.new("Vane_Rubber")
    m.use_nodes = True
    bsdf = m.node_tree.nodes["Principled BSDF"]
    bsdf.inputs["Base Color"].default_value = (0.012, 0.013, 0.014, 1.0)
    bsdf.inputs["Roughness"].default_value = 0.82
    mats["rubber"] = m

    # 6. Smoked Curved Visor Glass (crisp softbox reflection over eyes)
    m = bpy.data.materials.new("Vane_VisorGlass")
    m.use_nodes = True
    nt = m.node_tree
    nt.nodes.clear()
    out = nt.nodes.new("ShaderNodeOutputMaterial")
    mix = nt.nodes.new("ShaderNodeMixShader")
    trans = nt.nodes.new("ShaderNodeBsdfTransparent")
    trans.inputs["Color"].default_value = (0.72, 0.76, 0.74, 1.0)
    glossy = nt.nodes.new("ShaderNodeBsdfGlossy")
    glossy.inputs["Color"].default_value = (0.92, 0.96, 0.98, 1.0)
    glossy.inputs["Roughness"].default_value = 0.095
    fresnel = nt.nodes.new("ShaderNodeLayerWeight")
    fresnel.inputs["Blend"].default_value = 0.075
    nt.links.new(fresnel.outputs["Facing"], mix.inputs["Fac"])
    nt.links.new(trans.outputs["BSDF"], mix.inputs[1])
    nt.links.new(glossy.outputs["BSDF"], mix.inputs[2])
    nt.links.new(mix.outputs["Shader"], out.inputs["Surface"])
    mats["visor_glass"] = m

    # 7. Visor Oscilloscope Eyes (Emissive Texture)
    m = bpy.data.materials.new("Vane_EyesScreen")
    m.use_nodes = True
    nt = m.node_tree
    bsdf = nt.nodes["Principled BSDF"]
    bsdf.inputs["Base Color"].default_value = (0.005, 0.008, 0.006, 1.0)
    bsdf.inputs["Roughness"].default_value = 0.25
    tex = nt.nodes.new("ShaderNodeTexImage")
    tex.name = "EyesTex"
    tex.image = load_image(os.path.join(TEX_DIR, "eyes_pass.png"), "sRGB")
    tex.extension = "EXTEND"
    nt.links.new(tex.outputs["Color"], bsdf.inputs["Emission Color"])
    bsdf.inputs["Emission Strength"].default_value = 4.0
    mats["eyes"] = m

    # 8. Cabochon Status Jewel (Backlit Translucent Optical Glass — rich saturated AgX color)
    m = bpy.data.materials.new("Vane_Jewel")
    m.use_nodes = True
    bsdf = m.node_tree.nodes["Principled BSDF"]
    bsdf.inputs["Base Color"].default_value = (0.01, 0.36, 0.08, 1.0)
    bsdf.inputs["Roughness"].default_value = 0.05
    bsdf.inputs["IOR"].default_value = 1.54
    if "Transmission Weight" in bsdf.inputs:
        bsdf.inputs["Transmission Weight"].default_value = 0.78
    if "Coat Weight" in bsdf.inputs:
        bsdf.inputs["Coat Weight"].default_value = 1.0
        bsdf.inputs["Coat Roughness"].default_value = 0.02
    bsdf.inputs["Emission Color"].default_value = (0.08, 0.72, 0.22, 1.0)
    bsdf.inputs["Emission Strength"].default_value = 0.75
    mats["jewel"] = m

    # 9. Striped Railway Barrier Arm
    m = bpy.data.materials.new("Vane_ArmStripes")
    m.use_nodes = True
    nt = m.node_tree
    bsdf = nt.nodes["Principled BSDF"]
    tex = nt.nodes.new("ShaderNodeTexImage")
    tex.image = load_image(os.path.join(TEX_DIR, "arm_stripes.png"), "sRGB")
    nt.links.new(tex.outputs["Color"], bsdf.inputs["Base Color"])
    bsdf.inputs["Metallic"].default_value = 0.48
    bsdf.inputs["Roughness"].default_value = 0.30
    mats["arm_stripes"] = m

    # 10. Frosted Glowing LED Pill Tip (rich saturated glow without blowing out to white)
    m = bpy.data.materials.new("Vane_ArmTip")
    m.use_nodes = True
    bsdf = m.node_tree.nodes["Principled BSDF"]
    bsdf.inputs["Base Color"].default_value = (0.14, 0.92, 0.28, 1.0)
    bsdf.inputs["Roughness"].default_value = 0.26
    bsdf.inputs["Emission Color"].default_value = (0.14, 0.92, 0.28, 1.0)
    bsdf.inputs["Emission Strength"].default_value = 3.2
    mats["arm_tip"] = m

    # 11. Rich Dark Espresso-Walnut Studio Desk (catches colored reflections & crisp contact shadows)
    m = bpy.data.materials.new("Studio_Desk")
    m.use_nodes = True
    nt = m.node_tree
    bsdf = nt.nodes["Principled BSDF"]
    bsdf.inputs["Metallic"].default_value = 0.02
    if "Coat Weight" in bsdf.inputs:
        bsdf.inputs["Coat Weight"].default_value = 0.24
        bsdf.inputs["Coat Roughness"].default_value = 0.18
    tex_coord = nt.nodes.new("ShaderNodeTexCoord")
    mapping = nt.nodes.new("ShaderNodeMapping")
    mapping.inputs["Scale"].default_value = (1.6, 8.5, 1.0)
    noise1 = nt.nodes.new("ShaderNodeTexNoise")
    noise1.inputs["Scale"].default_value = 2.8
    noise1.inputs["Detail"].default_value = 10.0
    noise1.inputs["Roughness"].default_value = 0.62
    noise1.inputs["Distortion"].default_value = 0.65
    col_ramp = nt.nodes.new("ShaderNodeValToRGB")
    col_ramp.color_ramp.elements[0].position = 0.25
    col_ramp.color_ramp.elements[0].color = (0.011, 0.007, 0.006, 1.0)
    col_ramp.color_ramp.elements[1].position = 0.78
    col_ramp.color_ramp.elements[1].color = (0.027, 0.016, 0.011, 1.0)
    ramp = nt.nodes.new("ShaderNodeMapRange")
    ramp.inputs["To Min"].default_value = 0.22
    ramp.inputs["To Max"].default_value = 0.44
    bump = nt.nodes.new("ShaderNodeBump")
    bump.inputs["Strength"].default_value = 0.045
    bump.inputs["Distance"].default_value = 0.005
    nt.links.new(tex_coord.outputs["Object"], mapping.inputs["Vector"])
    nt.links.new(mapping.outputs["Vector"], noise1.inputs["Vector"])
    nt.links.new(noise1.outputs["Fac"], col_ramp.inputs["Fac"])
    nt.links.new(col_ramp.outputs["Color"], bsdf.inputs["Base Color"])
    nt.links.new(noise1.outputs["Fac"], ramp.inputs["Value"])
    nt.links.new(ramp.outputs["Result"], bsdf.inputs["Roughness"])
    nt.links.new(noise1.outputs["Fac"], bump.inputs["Height"])
    nt.links.new(bump.outputs["Normal"], bsdf.inputs["Normal"])
    mats["desk"] = m

    # 12. Space Black MacBook Pro Aluminum (subtle edge sheen so hardware reads clearly in dark studio)
    m = bpy.data.materials.new("MacBook_SpaceBlack")
    m.use_nodes = True
    bsdf = m.node_tree.nodes["Principled BSDF"]
    bsdf.inputs["Base Color"].default_value = (0.056, 0.060, 0.066, 1.0)
    bsdf.inputs["Metallic"].default_value = 0.90
    bsdf.inputs["Roughness"].default_value = 0.25
    mats["mac_alum"] = m

    # 12b. Glossy Black MacBook Display Glass Bezel
    m = bpy.data.materials.new("MacBook_BezelGlass")
    m.use_nodes = True
    bsdf = m.node_tree.nodes["Principled BSDF"]
    bsdf.inputs["Base Color"].default_value = (0.003, 0.003, 0.004, 1.0)
    bsdf.inputs["Metallic"].default_value = 0.05
    bsdf.inputs["Roughness"].default_value = 0.04
    if "Coat Weight" in bsdf.inputs:
        bsdf.inputs["Coat Weight"].default_value = 1.0
        bsdf.inputs["Coat Roughness"].default_value = 0.02
    mats["mac_bezel"] = m

    # 12c. Matte Sculpted MacBook Keycaps (catch colored screen spill light!)
    m = bpy.data.materials.new("MacBook_Keycap")
    m.use_nodes = True
    bsdf = m.node_tree.nodes["Principled BSDF"]
    bsdf.inputs["Base Color"].default_value = (0.015, 0.016, 0.018, 1.0)
    bsdf.inputs["Metallic"].default_value = 0.02
    bsdf.inputs["Roughness"].default_value = 0.32
    if "Coat Weight" in bsdf.inputs:
        bsdf.inputs["Coat Weight"].default_value = 0.18
        bsdf.inputs["Coat Roughness"].default_value = 0.24
    mats["mac_keycap"] = m

    # 12d. Ultra-Subtle Backlit Keyboard Under-Glow (sleek Space Black, never white checkerboard!)
    m = bpy.data.materials.new("MacBook_KeyBacklight")
    m.use_nodes = True
    bsdf = m.node_tree.nodes["Principled BSDF"]
    bsdf.inputs["Base Color"].default_value = (0.003, 0.003, 0.004, 1.0)
    bsdf.inputs["Roughness"].default_value = 0.80
    bsdf.inputs["Emission Color"].default_value = (0.78, 0.88, 0.98, 1.0)
    bsdf.inputs["Emission Strength"].default_value = 0.025
    mats["mac_keybg"] = m

    # 13. MacBook Screen (truly emissive glass display with silky anti-reflective sheen & optical bloom)
    m = bpy.data.materials.new("MacBook_Screen")
    m.use_nodes = True
    nt = m.node_tree
    bsdf = nt.nodes["Principled BSDF"]
    bsdf.inputs["Base Color"].default_value = (0.0, 0.0, 0.0, 1.0)
    bsdf.inputs["Roughness"].default_value = 0.18
    if "Specular IOR Level" in bsdf.inputs:
        bsdf.inputs["Specular IOR Level"].default_value = 0.22
    if "Coat Weight" in bsdf.inputs:
        bsdf.inputs["Coat Weight"].default_value = 0.18
        bsdf.inputs["Coat Roughness"].default_value = 0.10
    tex = nt.nodes.new("ShaderNodeTexImage")
    tex.name = "ScreenTex"
    screen_img = os.path.join(REPO_ROOT, "site", "xf-web-dark.webp")
    tex.image = load_image(screen_img, "sRGB")
    nt.links.new(tex.outputs["Color"], bsdf.inputs["Emission Color"])
    bsdf.inputs["Emission Strength"].default_value = 2.15
    mats["mac_screen"] = m

    # 14. Dark Studio Backdrop / Curtains
    m = bpy.data.materials.new("Studio_Backdrop")
    m.use_nodes = True
    bsdf = m.node_tree.nodes["Principled BSDF"]
    bsdf.inputs["Base Color"].default_value = (0.012, 0.014, 0.015, 1.0)
    bsdf.inputs["Roughness"].default_value = 0.88
    mats["backdrop"] = m

    return mats


def make_octagon_prism(name, radius, height, bevel_w=0.04, chamfer_ratio=0.38):
    """Create a sleek octagonal plinth matching V1 Refined (flat front/back/sides, 45° corners)."""
    bm = bmesh.new()
    # 8 vertices of a chamfered square
    a = radius
    b = radius * (1.0 - chamfer_ratio)
    pts = [
        (b, -a), (a, -b), (a, b), (b, a),
        (-b, a), (-a, b), (-a, -b), (-b, -a),
    ]
    bottom = [bm.verts.new((x, y, 0.0)) for x, y in pts]
    top = [bm.verts.new((x, y, height)) for x, y in pts]
    bm.faces.new(list(reversed(bottom)))
    bm.faces.new(top)
    n = len(pts)
    for i in range(n):
        j = (i + 1) % n
        bm.faces.new([bottom[i], bottom[j], top[j], top[i]])

    bmesh.ops.bevel(
        bm,
        geom=list(bm.edges),
        offset=bevel_w,
        segments=4,
        profile=0.5,
        affect="EDGES",
        clamp_overlap=True,
    )
    mesh = bpy.data.meshes.new(name)
    bm.to_mesh(mesh)
    bm.free()
    obj = bpy.data.objects.new(name, mesh)
    bpy.context.collection.objects.link(obj)
    for p in obj.data.polygons:
        p.use_smooth = True
    return obj


def make_dome_body(name, radius=0.78, straight_h=0.82, dome_h=0.68, segs=96):
    """Lathe-profiled chubby matte-obsidian dome matching V1 Refined."""
    bm = bmesh.new()
    profile = []
    # Slight inset base lip
    profile.append((0.02, 0.0))
    profile.append((radius * 0.94, 0.0))
    profile.append((radius, 0.035))
    profile.append((radius, straight_h))
    # Smooth super-elliptical dome crown (chubby & cute!)
    steps = 22
    for i in range(1, steps + 1):
        t = i / steps
        ang = t * (math.pi / 2.0)
        # Slightly fuller shoulder than a pure sphere
        r = radius * (math.cos(ang) ** 0.92)
        z = straight_h + dome_h * (math.sin(ang) ** 0.95)
        profile.append((max(0.005, r), z))

    rings = []
    for r, z in profile:
        ring = []
        for s in range(segs):
            a = (s / segs) * math.tau
            ring.append(bm.verts.new((math.cos(a) * r, math.sin(a) * r, z)))
        rings.append(ring)

    for i in range(len(rings) - 1):
        r0, r1 = rings[i], rings[i + 1]
        for s in range(segs):
            sn = (s + 1) % segs
            bm.faces.new([r0[s], r0[sn], r1[sn], r1[s]])

    # Cap top
    bm.faces.new(rings[-1])

    mesh = bpy.data.meshes.new(name)
    bm.to_mesh(mesh)
    bm.free()
    obj = bpy.data.objects.new(name, mesh)
    bpy.context.collection.objects.link(obj)
    for p in obj.data.polygons:
        p.use_smooth = True
    return obj


def make_curved_visor_panel(name, radius, width_rad, height, z_center, u_segs=40, v_segs=20, corner_r=0.14, is_ring=False, ring_w=0.045):
    """Smooth curved pill-shaped mesh hugging Vane's cylindrical front (-Y face) with zero corner pinching."""
    bm = bmesh.new()
    uv_layer = bm.loops.layers.uv.new("UVMap")

    half_w = width_rad * radius * 0.5
    half_h = height * 0.5

    def wrap_pt(x_flat, z_flat, r_override=None):
        rr = r_override if r_override is not None else radius
        theta = x_flat / rr
        return (math.sin(theta) * rr, -math.cos(theta) * rr, z_center + z_flat)

    def rounded_perimeter(hw, hh, cr, segs_per_arc=12, segs_per_edge=16):
        # Clockwise perimeter of rounded rect in (x, z), with subdivided straight edges
        # so the top/bottom chords hug the cylindrical curvature cleanly!
        pts = []
        corners = [
            (hw - cr, hh - cr, 0.0, math.pi * 0.5),
            (-(hw - cr), hh - cr, math.pi * 0.5, math.pi),
            (-(hw - cr), -(hh - cr), math.pi, math.pi * 1.5),
            (hw - cr, -(hh - cr), math.pi * 1.5, math.tau),
        ]
        arc_chains = []
        for cx, cz, a0, a1 in corners:
            chain = []
            for k in range(segs_per_arc + 1):
                a = a0 + (a1 - a0) * (k / segs_per_arc)
                chain.append((cx + math.cos(a) * cr, cz + math.sin(a) * cr))
            arc_chains.append(chain)
        for ci in range(4):
            chain = arc_chains[ci]
            nxt = arc_chains[(ci + 1) % 4]
            pts.extend(chain)
            # Subdivide straight edge from chain[-1] to nxt[0]
            x0, z0 = chain[-1]
            x1, z1 = nxt[0]
            for s in range(1, segs_per_edge):
                t = s / segs_per_edge
                pts.append((x0 + (x1 - x0) * t, z0 + (z1 - z0) * t))
        return pts

    if is_ring:
        # Clean seamless tubular bezel rim hugging the cylinder
        outer = rounded_perimeter(half_w + ring_w, half_h + ring_w, corner_r + ring_w * 0.8)
        inner = rounded_perimeter(half_w, half_h, corner_r)
        n = len(outer)
        v_out_b = [bm.verts.new(wrap_pt(x, z, radius - 0.025)) for x, z in outer]
        v_out_f = [bm.verts.new(wrap_pt(x, z, radius + 0.028)) for x, z in outer]
        v_in_f = [bm.verts.new(wrap_pt(x, z, radius + 0.028)) for x, z in inner]
        v_in_b = [bm.verts.new(wrap_pt(x, z, radius - 0.015)) for x, z in inner]
        for i in range(n):
            j = (i + 1) % n
            bm.faces.new([v_out_b[i], v_out_b[j], v_out_f[j], v_out_f[i]])
            bm.faces.new([v_out_f[i], v_out_f[j], v_in_f[j], v_in_f[i]])
            bm.faces.new([v_in_f[i], v_in_f[j], v_in_b[j], v_in_b[i]])
    else:
        # Radial rings from center to smooth rounded perimeter -> zero corner artifacts!
        perim = rounded_perimeter(half_w, half_h, corner_r, segs_per_arc=10)
        n = len(perim)
        rings_n = 8
        center_v = bm.verts.new(wrap_pt(0.0, 0.0))
        ring_verts = []
        for ir in range(1, rings_n + 1):
            frac = ir / rings_n
            rv = []
            for x, z in perim:
                rv.append(bm.verts.new(wrap_pt(x * frac, z * frac)))
            ring_verts.append(rv)

        def uv_of(x, z):
            return ((x / (2.0 * half_w)) + 0.5, (z / (2.0 * half_h)) + 0.5)

        # Center fan
        for i in range(n):
            j = (i + 1) % n
            f = bm.faces.new([center_v, ring_verts[0][i], ring_verts[0][j]])
            f.loops[0][uv_layer].uv = (0.5, 0.5)
            f.loops[1][uv_layer].uv = uv_of(perim[i][0] / rings_n, perim[i][1] / rings_n)
            f.loops[2][uv_layer].uv = uv_of(perim[j][0] / rings_n, perim[j][1] / rings_n)

        # Concentric quads
        for ir in range(rings_n - 1):
            f0 = (ir + 1) / rings_n
            f1 = (ir + 2) / rings_n
            for i in range(n):
                j = (i + 1) % n
                f = bm.faces.new([ring_verts[ir][i], ring_verts[ir + 1][i], ring_verts[ir + 1][j], ring_verts[ir][j]])
                f.loops[0][uv_layer].uv = uv_of(perim[i][0] * f0, perim[i][1] * f0)
                f.loops[1][uv_layer].uv = uv_of(perim[i][0] * f1, perim[i][1] * f1)
                f.loops[2][uv_layer].uv = uv_of(perim[j][0] * f1, perim[j][1] * f1)
                f.loops[3][uv_layer].uv = uv_of(perim[j][0] * f0, perim[j][1] * f0)

    mesh = bpy.data.meshes.new(name)
    bm.to_mesh(mesh)
    bm.free()
    obj = bpy.data.objects.new(name, mesh)
    bpy.context.collection.objects.link(obj)
    for p in obj.data.polygons:
        p.use_smooth = True
    return obj


def build_vane(mats):
    root = bpy.data.objects.new("Vane_Root", None)
    bpy.context.collection.objects.link(root)

    # 1. Matte Rubber Base Pad
    pad = make_octagon_prism("Vane_RubberPad", radius=0.95, height=0.065, bevel_w=0.015, chamfer_ratio=0.36)
    pad.data.materials.append(mats["rubber"])
    pad.parent = root

    # 2. Heavy Chamfered Brushed-Brass Octagonal Plinth
    plinth = make_octagon_prism("Vane_BrassPlinth", radius=0.97, height=0.31, bevel_w=0.055, chamfer_ratio=0.36)
    plinth.location.z = 0.055
    plinth.data.materials.append(mats["brass"])
    plinth.parent = root

    # 3. Tiny Flush Forest-Green (#1a7f37) Enamel Square Inset on Front-Left Chamfer!
    # Front-left chamfer connects (-b, -a) to (-a, -b), midpoint at (-0.795, -0.795), facing (-1, -1)
    bpy.ops.mesh.primitive_cube_add(size=1.0)
    inset_frame = bpy.context.active_object
    inset_frame.name = "Vane_GreenInsetFrame"
    inset_frame.scale = (0.145, 0.03, 0.145)
    inset_frame.location = (-0.79, -0.79, 0.19)
    inset_frame.rotation_euler = (0.0, 0.0, -math.radians(45))
    inset_frame.data.materials.append(mats["obsidian"])
    inset_frame.parent = root

    bpy.ops.mesh.primitive_cube_add(size=1.0)
    inset = bpy.context.active_object
    inset.name = "Vane_GreenInset"
    inset.scale = (0.115, 0.036, 0.115)
    inset.location = (-0.792, -0.792, 0.19)
    inset.rotation_euler = (0.0, 0.0, -math.radians(45))
    inset.data.materials.append(mats["xf_green"])
    inset.parent = root

    # 4. Chubby Matte-Obsidian Dome Body (tall straight cylinder zone so visor never clips!)
    body_z0 = 0.35
    body = make_dome_body("Vane_Body", radius=0.78, straight_h=1.06, dome_h=0.52, segs=96)
    body.location.z = body_z0
    body.data.materials.append(mats["obsidian"])
    body.parent = root

    # 5. Recessed Curved Smoked-Glass Visor (seamless bezel rim + emissive eyes + glossy curved glass)
    visor_z = body_z0 + 0.76
    bezel = make_curved_visor_panel(
        "Vane_VisorBezel", radius=0.798, width_rad=1.24, height=0.49, z_center=visor_z, corner_r=0.17, is_ring=True, ring_w=0.044
    )
    bezel.data.materials.append(mats["obsidian"])
    bezel.parent = root

    # Emissive curved eye screen nested cleanly inside bezel
    eyes_mesh = make_curved_visor_panel("Vane_EyesScreen", radius=0.802, width_rad=1.24, height=0.49, z_center=visor_z, corner_r=0.17)
    eyes_mesh.data.materials.append(mats["eyes"])
    eyes_mesh.parent = root

    # Glossy curved smoked-glass cover slightly proud of eye screen for studio softbox glare
    glass = make_curved_visor_panel("Vane_VisorGlass", radius=0.818, width_rad=1.24, height=0.49, z_center=visor_z, corner_r=0.17)
    glass.data.materials.append(mats["visor_glass"])
    glass.parent = root

    # 6. Top Knurled Brushed-Brass Crown Dial + Translucent Cabochon Jewel
    crown_pivot = bpy.data.objects.new("Vane_Crown_Pivot", None)
    crown_pivot.location = (0.0, 0.0, body_z0 + 1.56)
    crown_pivot.parent = root
    bpy.context.collection.objects.link(crown_pivot)

    # Smooth brass base flange ring
    bpy.ops.mesh.primitive_cylinder_add(vertices=64, radius=0.255, depth=0.055)
    flange = bpy.context.active_object
    flange.name = "Vane_CrownFlange"
    flange.location = (0.0, 0.0, 0.025)
    flange.data.materials.append(mats["brass"])
    for p in flange.data.polygons:
        p.use_smooth = True
    flange.parent = crown_pivot

    # Knurled brass dial drum
    bpy.ops.mesh.primitive_cylinder_add(vertices=72, radius=0.29, depth=0.175)
    dial = bpy.context.active_object
    dial.name = "Vane_CrownDial"
    dial.location = (0.0, 0.0, 0.13)
    dial.data.materials.append(mats["knurled_brass"])
    bev = dial.modifiers.new("Bevel", "BEVEL")
    bev.width = 0.015
    bev.segments = 3
    for p in dial.data.polygons:
        p.use_smooth = True
    dial.parent = crown_pivot

    # Smooth top brass bezel ring holding the cabochon
    bpy.ops.mesh.primitive_cylinder_add(vertices=64, radius=0.25, depth=0.04)
    jrim = bpy.context.active_object
    jrim.name = "Vane_JewelRim"
    jrim.location = (0.0, 0.0, 0.22)
    jrim.data.materials.append(mats["brass"])
    for p in jrim.data.polygons:
        p.use_smooth = True
    jrim.parent = crown_pivot

    # Translucent glowing cabochon jewel dome
    bpy.ops.mesh.primitive_uv_sphere_add(segments=48, ring_count=24, radius=0.215)
    jewel = bpy.context.active_object
    jewel.name = "Vane_StatusJewel"
    jewel.scale = (1.0, 1.0, 0.68)
    jewel.location = (0.0, 0.0, 0.235)
    jewel.data.materials.append(mats["jewel"])
    for p in jewel.data.polygons:
        p.use_smooth = True
    jewel.parent = crown_pivot

    # 7. Right-Mounted Knurled Brass Pivot Hinge & Striped Railway Barrier Arm
    # Positioned slightly forward so the arm clears Vane's front belly cleanly in Warn & Critical!
    arm_pivot = bpy.data.objects.new("Vane_Arm_Pivot", None)
    arm_pivot.location = (0.86, -0.58, body_z0 + 0.34)
    arm_pivot.parent = root
    bpy.context.collection.objects.link(arm_pivot)

    # Dark anodized boss joining hinge cleanly into Vane's right flank
    bpy.ops.mesh.primitive_cube_add(size=1.0)
    boss = bpy.context.active_object
    boss.name = "Vane_HingeBoss"
    boss.scale = (0.34, 0.56, 0.32)
    boss.location = (0.72, -0.34, body_z0 + 0.34)
    bpy.ops.object.transform_apply(scale=True)
    bev = boss.modifiers.new("Bevel", "BEVEL")
    bev.width = 0.05
    bev.segments = 4
    boss.data.materials.append(mats["obsidian"])
    for p in boss.data.polygons:
        p.use_smooth = True
    boss.parent = root

    # Knurled brass hinge cylinder (sits forward in front of arm root so arm emerges cleanly behind cap!)
    bpy.ops.mesh.primitive_cylinder_add(vertices=64, radius=0.185, depth=0.38)
    hinge_drum = bpy.context.active_object
    hinge_drum.name = "Vane_HingeDrum"
    hinge_drum.rotation_euler = (math.pi / 2.0, 0.0, 0.0)
    hinge_drum.location = (0.0, -0.18, 0.0)
    hinge_drum.data.materials.append(mats["knurled_brass"])
    for p in hinge_drum.data.polygons:
        p.use_smooth = True
    hinge_drum.parent = arm_pivot

    # Smooth brushed brass front end-cap disc protruding cleanly past the arm root
    bpy.ops.mesh.primitive_cylinder_add(vertices=48, radius=0.15, depth=0.43)
    hinge_cap = bpy.context.active_object
    hinge_cap.name = "Vane_HingeCap"
    hinge_cap.rotation_euler = (math.pi / 2.0, 0.0, 0.0)
    hinge_cap.location = (0.0, -0.18, 0.0)
    hinge_cap.data.materials.append(mats["brass"])
    bev = hinge_cap.modifiers.new("Bevel", "BEVEL")
    bev.width = 0.015
    bev.segments = 3
    for p in hinge_cap.data.polygons:
        p.use_smooth = True
    hinge_cap.parent = arm_pivot

    # Striped Railway Barrier Arm seated right behind the brass front cap (y = -0.27) clearing Vane (-0.78)!
    arm_len = 1.46
    arm_y = -0.27
    bpy.ops.mesh.primitive_cube_add(size=1.0)
    arm_bar = bpy.context.active_object
    arm_bar.name = "Vane_BarrierArm"
    arm_bar.scale = (arm_len, 0.072, 0.142)
    arm_bar.location = (arm_len * 0.5 + 0.05, arm_y, 0.0)
    bpy.ops.object.transform_apply(scale=True)
    bev = arm_bar.modifiers.new("Bevel", "BEVEL")
    bev.width = 0.012
    bev.segments = 2
    arm_bar.data.materials.append(mats["arm_stripes"])
    # Clean planar UV projection on front/back faces along X/Z
    bm = bmesh.new()
    bm.from_mesh(arm_bar.data)
    uv_layer = bm.loops.layers.uv.verify()
    for f in bm.faces:
        for loop in f.loops:
            co = loop.vert.co
            u = (co.x + arm_len * 0.5) / arm_len
            v = (co.z + 0.071) / 0.142
            loop[uv_layer].uv = (u, v)
    bm.to_mesh(arm_bar.data)
    bm.free()
    arm_bar.parent = arm_pivot

    # Frosted Glowing Pill LED Tip at far end of barrier arm
    bpy.ops.mesh.primitive_cylinder_add(vertices=32, radius=0.073, depth=0.18)
    tip_cyl = bpy.context.active_object
    tip_cyl.name = "Vane_ArmTipCyl"
    tip_cyl.rotation_euler = (0.0, math.pi / 2.0, 0.0)
    tip_cyl.location = (arm_len + 0.135, arm_y, 0.0)
    tip_cyl.data.materials.append(mats["arm_tip"])
    for p in tip_cyl.data.polygons:
        p.use_smooth = True
    tip_cyl.parent = arm_pivot

    bpy.ops.mesh.primitive_uv_sphere_add(segments=32, ring_count=16, radius=0.073)
    tip_end = bpy.context.active_object
    tip_end.name = "Vane_ArmTipCap"
    tip_end.location = (arm_len + 0.225, arm_y, 0.0)
    tip_end.data.materials.append(mats["arm_tip"])
    for p in tip_end.data.polygons:
        p.use_smooth = True
    tip_end.parent = arm_pivot

    # Dynamic Status Point Light attached to LED tip (casts green/amber/crimson glow on brass & desk!)
    ld = bpy.data.lights.new("Vane_TipLight", type="POINT")
    ld.energy = 10.0
    ld.shadow_soft_size = 0.22
    tip_light = bpy.data.objects.new("Vane_TipLight", ld)
    tip_light.location = (arm_len + 0.20, arm_y - 0.14, 0.0)
    tip_light.visible_glossy = False
    bpy.context.collection.objects.link(tip_light)
    tip_light.parent = arm_pivot

    # Subtle status bounce light right in front of visor (non-glossy so no artificial orb in glass!)
    vld = bpy.data.lights.new("Vane_VisorBounce", type="POINT")
    vld.energy = 3.2
    vld.shadow_soft_size = 0.35
    visor_light = bpy.data.objects.new("Vane_VisorBounce", vld)
    visor_light.location = (0.0, -1.15, visor_z - 0.15)
    visor_light.visible_glossy = False
    bpy.context.collection.objects.link(visor_light)
    visor_light.parent = root

    return root, crown_pivot, arm_pivot, tip_light, visor_light


def build_macbook(mats):
    root = bpy.data.objects.new("MacBook_Root", None)
    bpy.context.collection.objects.link(root)

    # Unibody base (16" proportions scaled relative to Vane as a palm-sized desk buddy)
    bpy.ops.mesh.primitive_cube_add(size=1.0)
    base = bpy.context.active_object
    base.name = "MacBook_Base"
    base.scale = (5.4, 3.7, 0.14)
    base.location = (0.0, 0.0, 0.07)
    bpy.ops.object.transform_apply(scale=True)
    bev = base.modifiers.new("Bevel", "BEVEL")
    bev.width = 0.045
    bev.segments = 6
    base.data.materials.append(mats["mac_alum"])
    for p in base.data.polygons:
        p.use_smooth = True
    base.parent = root

    # Keyboard recessed well with subtle white backlight seam
    bpy.ops.mesh.primitive_cube_add(size=1.0)
    kb = bpy.context.active_object
    kb.name = "MacBook_Keyboard"
    kb.scale = (4.42, 1.78, 0.025)
    kb.location = (0.0, 0.42, 0.132)
    kb.data.materials.append(mats["mac_keybg"])
    kb.parent = root

    # Sculpted 3D chiclet keycaps mesh (6 rows x 14 cols) so oblique UI shots show real hardware!
    bm_keys = bmesh.new()
    rows = 6
    cols = 14
    kb_w, kb_d = 4.30, 1.66
    gap = 0.038
    kw = (kb_w - gap * (cols + 1)) / cols
    kd = (kb_d - gap * (rows + 1)) / rows
    kh = 0.026
    x_start = -kb_w * 0.5 + gap + kw * 0.5
    y_start = 0.42 - kb_d * 0.5 + gap + kd * 0.5
    z_base = 0.144
    for r in range(rows):
        c = 0
        while c < cols:
            # Make spacebar span 5 columns on front row (r == 0)
            span = 5 if (r == 0 and c == 4) else 1
            actual_w = kw * span + gap * (span - 1)
            cx = x_start + c * (kw + gap) + (actual_w - kw) * 0.5
            cy = y_start + r * (kd + gap)
            hw, hd, hh = actual_w * 0.5, kd * 0.5, kh * 0.5
            top_inset = 0.012
            v0 = bm_keys.verts.new((cx - hw, cy - hd, z_base))
            v1 = bm_keys.verts.new((cx + hw, cy - hd, z_base))
            v2 = bm_keys.verts.new((cx + hw, cy + hd, z_base))
            v3 = bm_keys.verts.new((cx - hw, cy + hd, z_base))
            v4 = bm_keys.verts.new((cx - hw + top_inset, cy - hd + top_inset, z_base + kh))
            v5 = bm_keys.verts.new((cx + hw - top_inset, cy - hd + top_inset, z_base + kh))
            v6 = bm_keys.verts.new((cx + hw - top_inset, cy + hd - top_inset, z_base + kh))
            v7 = bm_keys.verts.new((cx - hw + top_inset, cy + hd - top_inset, z_base + kh))
            bm_keys.faces.new([v4, v5, v6, v7])
            bm_keys.faces.new([v0, v1, v5, v4])
            bm_keys.faces.new([v1, v2, v6, v5])
            bm_keys.faces.new([v2, v3, v7, v6])
            bm_keys.faces.new([v3, v0, v4, v7])
            c += span
    keys_mesh = bpy.data.meshes.new("MacBook_Keycaps")
    bm_keys.to_mesh(keys_mesh)
    bm_keys.free()
    keys_obj = bpy.data.objects.new("MacBook_Keycaps", keys_mesh)
    bpy.context.collection.objects.link(keys_obj)
    keys_obj.data.materials.append(mats["mac_keycap"])
    keys_obj.parent = root

    # Trackpad outline
    bpy.ops.mesh.primitive_cube_add(size=1.0)
    tp = bpy.context.active_object
    tp.name = "MacBook_Trackpad"
    tp.scale = (1.95, 1.15, 0.012)
    tp.location = (0.0, -1.08, 0.139)
    tp.data.materials.append(mats["mac_alum"])
    tp.parent = root

    # Lid pivot along back edge (+Y)
    lid_pivot = bpy.data.objects.new("MacBook_Lid_Pivot", None)
    lid_pivot.location = (0.0, 1.80, 0.14)
    lid_pivot.rotation_euler = (-math.radians(16.0), 0.0, 0.0)
    lid_pivot.parent = root
    bpy.context.collection.objects.link(lid_pivot)

    # Aluminum lid chassis (high bevel segments for zero edge jaggies)
    bpy.ops.mesh.primitive_cube_add(size=1.0)
    lid = bpy.context.active_object
    lid.name = "MacBook_Lid"
    lid.scale = (5.4, 0.065, 3.45)
    lid.location = (0.0, 0.0, 1.725)
    bpy.ops.object.transform_apply(scale=True)
    bev = lid.modifiers.new("Bevel", "BEVEL")
    bev.width = 0.028
    bev.segments = 6
    lid.data.materials.append(mats["mac_alum"])
    for p in lid.data.polygons:
        p.use_smooth = True
    lid.parent = lid_pivot

    # Glossy black glass bezel
    bpy.ops.mesh.primitive_plane_add(size=1.0)
    bezel = bpy.context.active_object
    bezel.name = "MacBook_Bezel"
    bezel.scale = (5.28, 3.34, 1.0)
    bezel.rotation_euler = (math.pi / 2.0, 0.0, 0.0)
    bezel.location = (0.0, -0.034, 1.725)
    bezel.data.materials.append(mats["mac_bezel"])
    bezel.parent = lid_pivot

    # Subtle MacBook Pro top-center camera notch
    bpy.ops.mesh.primitive_plane_add(size=1.0)
    notch = bpy.context.active_object
    notch.name = "MacBook_Notch"
    notch.scale = (0.64, 0.088, 1.0)
    notch.rotation_euler = (math.pi / 2.0, 0.0, 0.0)
    notch.location = (0.0, -0.039, 1.735 + 3.12 * 0.5 - 0.044)
    notch.data.materials.append(mats["mac_bezel"])
    notch.parent = lid_pivot

    # Emissive Retina Screen displaying xf UI
    bpy.ops.mesh.primitive_plane_add(size=1.0)
    scr = bpy.context.active_object
    scr.name = "MacBook_Screen"
    scr.scale = (5.06, 3.12, 1.0)
    scr.rotation_euler = (math.pi / 2.0, 0.0, 0.0)
    scr.location = (0.0, -0.037, 1.735)
    scr.data.materials.append(mats["mac_screen"])
    scr.parent = lid_pivot

    # Dynamic Screen Spill Light casting colored screen glow onto keyboard, palmrest, desk, and Vane!
    sld = bpy.data.lights.new("Screen_SpillLight", type="AREA")
    sld.shape = "RECTANGLE"
    sld.size = 4.6
    sld.size_y = 2.7
    sld.energy = 26.0
    sld.color = (0.45, 0.85, 0.65)
    if hasattr(sld, "spread"):
        sld.spread = math.radians(105.0)
    spill = bpy.data.objects.new("Screen_SpillLight", sld)
    spill.location = (0.0, -0.14, 1.735)
    # Local -Z of AREA light emits light; rotating +90 deg X points local -Z toward -Y (out from screen!)
    spill.rotation_euler = (-math.radians(90.0), 0.0, 0.0)
    spill.visible_glossy = False
    spill.visible_camera = False
    bpy.context.collection.objects.link(spill)
    spill.parent = lid_pivot

    # Position MacBook in the right background beside Vane
    root.location = (3.45, 2.35, 0.0)
    root.rotation_euler = (0.0, 0.0, -math.radians(18.0))
    return root


def build_environment_and_lights(mats):
    # Dark slate studio desk
    bpy.ops.mesh.primitive_plane_add(size=36.0)
    desk = bpy.context.active_object
    desk.name = "Studio_Desk"
    desk.data.materials.append(mats["desk"])

    # Soft pleated dark studio curtains/blinds in far background
    for i in range(-8, 9):
        bpy.ops.mesh.primitive_cylinder_add(vertices=24, radius=0.42, depth=14.0)
        pleat = bpy.context.active_object
        pleat.name = f"Backdrop_Curtain_{i}"
        pleat.location = (i * 0.78, 8.8 + (i % 2) * 0.14, 5.0)
        pleat.data.materials.append(mats["backdrop"])
        for p in pleat.data.polygons:
            p.use_smooth = True

    # Pitch-dark moody studio world (no flat ambient wash — crisp contact shadows!)
    world = bpy.data.worlds.new("Studio_World")
    bpy.context.scene.world = world
    world.use_nodes = True
    bg = world.node_tree.nodes["Background"]
    bg.inputs["Color"].default_value = (0.008, 0.011, 0.012, 1.0)
    bg.inputs["Strength"].default_value = 0.028

    def aim_obj(obj, target_vec):
        d = Vector(target_vec) - obj.location
        obj.rotation_euler = d.to_track_quat("-Z", "Y").to_euler()

    # 1. Sculpted Directional Key Softbox (high upper-left off-axis -> deep contact shadows & clean curved visor highlight)
    ld = bpy.data.lights.new("Key_Softbox", type="AREA")
    ld.shape = "RECTANGLE"
    ld.size = 1.65
    ld.size_y = 1.05
    ld.energy = 145.0
    ld.color = (1.0, 0.96, 0.91)
    if hasattr(ld, "spread"):
        ld.spread = math.radians(52.0)
    key = bpy.data.objects.new("Key_Softbox", ld)
    key.location = (-3.45, -2.55, 4.85)
    aim_obj(key, (0.05, 0.0, 0.92))
    bpy.context.collection.objects.link(key)

    # 2. Crisp Cool-Emerald Architectural Rim Light (back-left) separating matte obsidian dome from dark backdrop
    rld = bpy.data.lights.new("Rim_Left", type="AREA")
    rld.shape = "RECTANGLE"
    rld.size = 1.05
    rld.size_y = 2.6
    rld.energy = 175.0
    rld.color = (0.76, 0.96, 0.88)
    if hasattr(rld, "spread"):
        rld.spread = math.radians(56.0)
    rim = bpy.data.objects.new("Rim_Left", rld)
    rim.location = (-3.45, 2.05, 2.55)
    aim_obj(rim, (0.0, 0.0, 1.15))
    bpy.context.collection.objects.link(rim)

    # 3. Tight Side-Right Warm Brass Specular Kick (positioned off-axis so it gleams on brass without reflecting in visor glass!)
    fld = bpy.data.lights.new("Brass_Fill", type="AREA")
    fld.shape = "RECTANGLE"
    fld.size = 1.2
    fld.size_y = 0.45
    fld.energy = 32.0
    fld.color = (1.0, 0.90, 0.72)
    if hasattr(fld, "spread"):
        fld.spread = math.radians(52.0)
    fill = bpy.data.objects.new("Brass_Fill", fld)
    fill.location = (3.35, -1.65, 0.85)
    aim_obj(fill, (0.0, -0.35, 0.25))
    bpy.context.collection.objects.link(fill)

    # 4. Crisp Space Black MacBook Edge Rim Light (back-right high) so MacBook bezel & aluminum lid gleam!
    mld = bpy.data.lights.new("MacBook_EdgeRim", type="AREA")
    mld.shape = "RECTANGLE"
    mld.size = 0.75
    mld.size_y = 2.4
    mld.energy = 62.0
    mld.color = (0.72, 0.85, 0.98)
    if hasattr(mld, "spread"):
        mld.spread = math.radians(52.0)
    mrim = bpy.data.objects.new("MacBook_EdgeRim", mld)
    mrim.location = (5.2, 5.4, 3.6)
    aim_obj(mrim, (3.45, 2.35, 1.6))
    bpy.context.collection.objects.link(mrim)


def setup_camera():
    cd = bpy.data.cameras.new("Hero_Cam")
    cd.lens = 50.0  # 50mm cinema lens: full Vane (plinth + green inset + jewel + arm tip) + MacBook bokeh
    cd.dof.use_dof = True
    cd.dof.aperture_fstop = 2.0
    cam = bpy.data.objects.new("Hero_Cam", cd)
    bpy.context.collection.objects.link(cam)
    bpy.context.scene.camera = cam

    # Focus target Empty right on Vane's visor
    focus = bpy.data.objects.new("Cam_FocusTarget", None)
    focus.location = (0.05, -0.80, 1.12)
    bpy.context.collection.objects.link(focus)
    cd.dof.focus_object = focus

    # Hero 3/4 framing matching V1 Refined with generous breathing room top & bottom
    cam.location = (-1.55, -7.25, 2.08)
    direction = Vector((0.92, 0.25, 1.06)) - cam.location
    cam.rotation_euler = direction.to_track_quat("-Z", "Y").to_euler()
    return cam, focus


def apply_vane_state(state_name, mats, crown_pivot, arm_pivot, tip_light, visor_light):
    cfg = STATE_CONFIGS[state_name]
    # Swap eyes texture
    eyes_node = mats["eyes"].node_tree.nodes["EyesTex"]
    eyes_node.image = load_image(cfg["eyes_tex"], "sRGB")

    # Update jewel & LED tip colors
    j_bsdf = mats["jewel"].node_tree.nodes["Principled BSDF"]
    j_bsdf.inputs["Base Color"].default_value = (*cfg["jewel_col"], 1.0)
    j_bsdf.inputs["Emission Color"].default_value = (*cfg["color"], 1.0)

    t_bsdf = mats["arm_tip"].node_tree.nodes["Principled BSDF"]
    t_bsdf.inputs["Base Color"].default_value = (*cfg["color"], 1.0)
    t_bsdf.inputs["Emission Color"].default_value = (*cfg["color"], 1.0)

    # Rotate barrier arm & crown dial
    # At rotation_y = 0 arm points +X; negative rotation_y lifts +X toward +Z!
    # Wait: in Blender right-handed coords, +Y rotation moves +Z toward +X (clockwise looking from -Y).
    # So negative Y rotation moves +X UP toward +Z!
    arm_pivot.rotation_euler = (0.0, -math.radians(cfg["arm_deg"]), 0.0)
    crown_pivot.rotation_euler = (0.0, 0.0, math.radians(cfg["dial_deg"]))

    # Update dynamic point light spill
    tip_light.data.color = cfg["color"]
    tip_light.data.energy = cfg["light_energy"]
    visor_light.data.color = cfg["color"]
    visor_light.data.energy = cfg["light_energy"] * 0.35


def main():
    clear_scene()
    setup_render(samples=48, width=1280, height=720)
    mats = make_materials()
    build_environment_and_lights(mats)
    vane_root, crown_pivot, arm_pivot, tip_light, visor_light = build_vane(mats)
    build_macbook(mats)
    setup_camera()

    # Save master .blend file in Pass state
    apply_vane_state("pass", mats, crown_pivot, arm_pivot, tip_light, visor_light)
    blend_path = os.path.join(SCRIPT_DIR, "xf_studio.blend")
    bpy.ops.wm.save_as_mainfile(filepath=blend_path)
    print(f"Saved master Blender scene: {blend_path}")

    # Render Cycles preview stills for Pass, Warn, and Critical
    if "--no-render" not in sys.argv:
        for state in ("pass", "warn", "critical"):
            apply_vane_state(state, mats, crown_pivot, arm_pivot, tip_light, visor_light)
            out_file = os.path.join(PREV_DIR, f"blender_vane_{state}.png")
            bpy.context.scene.render.filepath = out_file
            bpy.ops.render.render(write_still=True)
            print(f"Rendered Cycles preview: {out_file}")


if __name__ == "__main__":
    main()
