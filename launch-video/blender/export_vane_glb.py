#!/usr/bin/env python3
"""
Export Vane (Vane_Root hierarchy) from xf_studio.blend to a compact, web-ready
glTF binary (site/vane.glb) with clean PBR materials, plus a transparent-background
Cycles poster image (site/vane-poster.png) and compact eye textures for live state switching.

Usage:
  blender --background launch-video/blender/xf_studio.blend \
          --python launch-video/blender/export_vane_glb.py
"""
import math
import os
import bpy

SCRIPT_DIR = os.path.dirname(os.path.abspath(__file__))
REPO_ROOT = os.path.abspath(os.path.join(SCRIPT_DIR, "..", ".."))
SITE_DIR = os.path.join(REPO_ROOT, "site")
TEX_DIR = os.path.join(SCRIPT_DIR, "textures")
GLB_OUT = os.path.join(SITE_DIR, "vane.glb")
POSTER_OUT = os.path.join(SITE_DIR, "vane-poster.png")


def collect_hierarchy(root):
    objs = [root]
    for child in root.children:
        objs.extend(collect_hierarchy(child))
    return objs


def make_clean_pbr(name, base_color, metallic=0.0, roughness=0.4, emission=None, emission_strength=0.0, alpha=1.0, img_path=None):
    mat = bpy.data.materials.new(name)
    mat.use_nodes = True
    nt = mat.node_tree
    nt.nodes.clear()
    out = nt.nodes.new("ShaderNodeOutputMaterial")
    bsdf = nt.nodes.new("ShaderNodeBsdfPrincipled")
    bsdf.inputs["Base Color"].default_value = (*base_color, 1.0)
    bsdf.inputs["Metallic"].default_value = metallic
    bsdf.inputs["Roughness"].default_value = roughness
    if alpha < 1.0:
        bsdf.inputs["Alpha"].default_value = alpha
        mat.blend_method = "BLEND" if hasattr(mat, "blend_method") else "BLEND"
    if emission is not None:
        bsdf.inputs["Emission Color"].default_value = (*emission, 1.0)
        bsdf.inputs["Emission Strength"].default_value = emission_strength
    if img_path is not None:
        tex = nt.nodes.new("ShaderNodeTexImage")
        img = bpy.data.images.load(img_path, check_existing=True)
        img.colorspace_settings.name = "sRGB"
        img.pack()
        tex.image = img
        nt.links.new(tex.outputs["Color"], bsdf.inputs["Base Color"])
        if emission_strength > 0.0:
            nt.links.new(tex.outputs["Color"], bsdf.inputs["Emission Color"])
    nt.links.new(bsdf.outputs["BSDF"], out.inputs["Surface"])
    return mat


def render_transparent_poster():
    """Render a crisp transparent-background Cycles still of Vane in Pass state as instant fallback."""
    scene = bpy.context.scene

    # Hide everything except Vane_Root hierarchy and studio lights
    vane_root = bpy.data.objects["Vane_Root"]
    vane_objs = set(collect_hierarchy(vane_root))
    hidden = []
    for obj in bpy.data.objects:
        if obj.type in ("MESH", "EMPTY") and obj not in vane_objs:
            if not obj.hide_render:
                obj.hide_render = True
                hidden.append(obj)

    # Pose Vane cleanly in hero Pass state (facing slightly camera-right)
    vane_root.location = (0.0, 0.0, 0.0)
    vane_root.rotation_euler = (0.0, 0.0, -math.radians(14.0))
    vane_root.scale = (1.0, 1.0, 1.0)
    bpy.data.objects["Vane_Arm_Pivot"].rotation_euler = (0.0, -math.radians(74.0), 0.0)
    bpy.data.objects["Vane_Crown_Pivot"].rotation_euler = (0.0, 0.0, 0.0)

    # Frame tightly on Vane with transparent film
    cam = bpy.data.objects["Hero_Cam"]
    from mathutils import Vector
    cam.location = Vector((-0.25, -4.75, 1.48))
    direction = Vector((0.28, 0.0, 1.12)) - cam.location
    cam.rotation_euler = direction.to_track_quat("-Z", "Y").to_euler()
    cam.data.lens = 58.0
    cam.data.dof.use_dof = False

    scene.render.film_transparent = True
    scene.render.resolution_x = 800
    scene.render.resolution_y = 800
    scene.render.image_settings.file_format = "PNG"
    scene.render.image_settings.color_mode = "RGBA"
    scene.cycles.samples = 48
    scene.cycles.use_denoising = True
    scene.cycles.denoiser = "OPENIMAGEDENOISE"
    scene.render.filepath = POSTER_OUT

    # Disable compositor bloom for clean alpha channel
    scene.use_nodes = False
    if hasattr(scene, "compositing_node_group"):
        try:
            scene.compositing_node_group = None
        except Exception:
            pass

    bpy.ops.render.render(write_still=True)
    print(f"Saved transparent poster: {POSTER_OUT}", flush=True)

    # Restore hidden objects (not strictly needed since we exit, but clean)
    for obj in hidden:
        obj.hide_render = False


def export_glb():
    """Rebuild glTF-clean materials on Vane meshes, apply modifiers, and export site/vane.glb."""
    vane_root = bpy.data.objects["Vane_Root"]
    vane_root.location = (0.0, 0.0, 0.0)
    vane_root.rotation_euler = (0.0, 0.0, 0.0)
    vane_root.scale = (1.0, 1.0, 1.0)
    bpy.data.objects["Vane_Arm_Pivot"].rotation_euler = (0.0, -math.radians(74.0), 0.0)
    bpy.data.objects["Vane_Crown_Pivot"].rotation_euler = (0.0, 0.0, 0.0)

    # Replace complex Cycles shader graphs with clean glTF-compatible PBR materials
    mat_map = {
        "Vane_Obsidian": make_clean_pbr("Vane_Obsidian", (0.032, 0.038, 0.036), metallic=0.22, roughness=0.40),
        "Vane_BrushedBrass": make_clean_pbr("Vane_BrushedBrass", (0.76, 0.58, 0.27), metallic=0.94, roughness=0.24),
        "Vane_KnurledBrass": make_clean_pbr("Vane_KnurledBrass", (0.72, 0.54, 0.24), metallic=0.95, roughness=0.30),
        "Vane_Rubber": make_clean_pbr("Vane_Rubber", (0.02, 0.022, 0.021), metallic=0.0, roughness=0.88),
        "Vane_XFGreen": make_clean_pbr("Vane_XFGreen", (0.04, 0.26, 0.08), metallic=0.05, roughness=0.22, emission=(0.06, 0.42, 0.14), emission_strength=0.4),
        "Vane_VisorGlass": make_clean_pbr("Vane_VisorGlass", (0.05, 0.07, 0.06), metallic=0.10, roughness=0.08, alpha=0.22),
        "Vane_EyesScreen": make_clean_pbr(
            "Vane_EyesScreen", (1.0, 1.0, 1.0), metallic=0.0, roughness=0.18,
            emission=(1.0, 1.0, 1.0), emission_strength=2.2,
            img_path=os.path.join(TEX_DIR, "eyes_pass.png"),
        ),
        "Vane_Jewel": make_clean_pbr(
            "Vane_Jewel", (0.04, 0.48, 0.14), metallic=0.08, roughness=0.12,
            emission=(0.14, 0.92, 0.28), emission_strength=1.8,
        ),
        "Vane_ArmStripes": make_clean_pbr(
            "Vane_ArmStripes", (1.0, 1.0, 1.0), metallic=0.08, roughness=0.28,
            img_path=os.path.join(TEX_DIR, "arm_stripes.png"),
        ),
        "Vane_ArmTip": make_clean_pbr(
            "Vane_ArmTip", (0.14, 0.92, 0.28), metallic=0.0, roughness=0.22,
            emission=(0.14, 0.92, 0.28), emission_strength=2.2,
        ),
    }

    vane_all = collect_hierarchy(vane_root)
    export_objs = [o for o in vane_all if o.type in ("MESH", "EMPTY")]

    # Assign clean PBR materials and ensure meshes are visible
    for obj in export_objs:
        obj.hide_viewport = False
        obj.hide_render = False
        if obj.type == "MESH" and obj.data.materials:
            old_name = obj.data.materials[0].name
            for k, new_m in mat_map.items():
                if old_name.startswith(k):
                    obj.data.materials[0] = new_m
                    break

    # Select only Vane hierarchy (excluding lights)
    bpy.ops.object.select_all(action="DESELECT")
    for obj in export_objs:
        obj.select_set(True)
    bpy.context.view_layer.objects.active = vane_root

    bpy.ops.export_scene.gltf(
        filepath=GLB_OUT,
        export_format="GLB",
        use_selection=True,
        export_apply=True,
        export_texcoords=True,
        export_normals=True,
        export_materials="EXPORT",
        export_image_format="WEBP",
        export_image_quality=88,
        export_yup=True,
        export_lights=False,
        export_cameras=False,
    )
    size_kb = os.path.getsize(GLB_OUT) / 1024.0
    print(f"Exported {GLB_OUT} ({size_kb:.1f} KB)", flush=True)


def main():
    render_transparent_poster()
    export_glb()


if __name__ == "__main__":
    main()
