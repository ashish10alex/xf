# `xf` Launch Video & 3D Mascot Kit (**Vane**)

Reusable Blender 5.3+ Cycles + Remotion 4 pipeline for producing cinematic 3D launch films, release trailers, and stills starring **Vane** (V1 Refined) alongside a Space Black MacBook Pro.

## Reusable Components

### 1. **Vane** 3D Mascot & Studio Scene (`blender/`)
- [`blender/make_textures.py`](blender/make_textures.py) — Procedurally generates all PBR and screen textures into `blender/textures/`:
  - `eyes_pass.png` (`^ ^` phosphor green), `eyes_warn.png` (`o_ಠ` amber), `eyes_critical.png` (fierce crimson glare)
  - `knurl_bump.png` (45° diamond knurling), `brushed_metal.png` (anisotropic brushed brass), `arm_stripes.png` (diagonal railway barrier arm)
- [`blender/build_scene.py`](blender/build_scene.py) — Procedurally builds and rigs the full scene into `blender/xf_studio.blend`:
  - **Vane (`Vane_Root`)**: matte-obsidian anodized dome, chamfered brushed-brass octagonal plinth with `#1a7f37` forest-green enamel inset, curved smoked-glass oscilloscope visor, diamond-knurled crown + backlit translucent status jewel (`Vane_Crown_Pivot`), right-mounted knurled brass pivot + striped railway barrier arm (`Vane_Arm_Pivot`) + dynamic status glow lights (`Vane_TipLight`, `Vane_VisorBounce`).
  - **Space Black MacBook Pro (`MacBook_Root` / `MacBook_Screen`)**: Nano-texture anti-glare screen ready to display any static screenshot or animated Remotion `.mp4`.
  - **Dark Studio**: Slate desk, pleated background curtains for bokeh, 3-point softbox/rim lighting, AgX color management.
  - Run `blender --background --python blender/build_scene.py` to regenerate `xf_studio.blend` and 3 state preview stills (`pass` / `warn` / `critical`). Pass `-- --no-render` to only build the `.blend` file.
- [`blender/animate_film.py`](blender/animate_film.py) — Parametric 3D camera + Vane choreography engine:
  - Reusable helpers: `screen_world_point(u, v)`, `screen_world_axes()`, `aim_camera(..., roll_deg=...)`, `setup_video_screen_texture()`, `set_vane_visual_state(state, eye_imgs)`, and easing curves.
  - Supports arbitrary resolution (`--res`), frame rate (`--fps`), sample count (`--samples`), and frame ranges (`--start` / `--end` / `--step`).

### 2. Remotion UI Screen Plates & End Card (`src/`)
- [`src/MacBookScreen.tsx`](src/MacBookScreen.tsx) — `1600×1000` (`16:10` MacBook Retina ratio, `30 fps`) modular React scenes using `xf`'s exact brand fonts (`public/fonts/`: `Martian Mono`, `Fragment Mono`, `Newsreader`) and `xf Dark` palette (`#0c0e0d`, `#8fd694`, `#1a7f37`, `#e3b341`, `#ff7b72`):
  - `ChaosPanes`, `CostScene`, `ImpactPRScene`, `AgentGrillScene`, `XfWebScene`, `GatePassScene`, `BenchmarkScene`, `LogoBloomScene`.
  - To make a new feature trailer, swap or add scenes here and keep the Blender 3D rig untouched!
- [`src/EndCard.tsx`](src/EndCard.tsx) — Reusable branded end card (`xf` badge, Newsreader italic tagline, warehouse list, `brew install`, `xf.dataformtools.com`).
- [`src/Root.tsx`](src/Root.tsx) — Remotion composition registry.

### 3. Reference Art & Audio (`refs/`, `assets/`)
- `refs/vane-v1-hero.jpg` & `refs/vane-3state-sheet.png` — Canonical Vane look-dev references.
- `assets/obsidian-glass.mp3` (full 60s Lyria track, 120 BPM) & `assets/score-36s.mp3` (36.0s master edit: drop at `10.0s`, final hit at `34.0s`).

## Quick Render Commands

Prerequisites on macOS: `brew install --cask blender`, `ffmpeg`, `python3` + `pillow`, `pnpm install` (inside `launch-video/`).

```bash
cd launch-video

# Fast 720p24 Cycles draft (~25 min on M2 Pro Metal GPU)
./render.sh

# Crisp 1080p24 final master (~55-70 min on M2 Pro Metal GPU)
./render.sh --res 1920x1080 --samples 20 --out out/xf-launch-1080p.mp4

# Preview/edit Remotion UI plates interactively in the browser
pnpm studio

# Render a quick 10-shot keyframe check (~30 sec on Metal GPU)
blender --background blender/xf_studio.blend \
  --python blender/animate_film.py -- --start 1 --end 816 --step 80 --samples 12
```
