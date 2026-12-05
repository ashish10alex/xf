#!/usr/bin/env bash
set -euo pipefail

# Reusable end-to-end render pipeline for xf 3D launch videos (Remotion + Blender Cycles + ffmpeg).
# Usage:
#   ./render.sh                                     # 720p24 fast draft (10 spp)
#   ./render.sh --res 1920x1080 --samples 24        # 1080p24 final master
#   ./render.sh --res 1920x1080 --samples 32 --fps 30 --out out/xf-launch-1080p30.mp4

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
cd "$SCRIPT_DIR"

RES="1280x720"
SAMPLES="10"
FPS="24"
AUDIO="assets/score-36s.mp3"
OUT="out/xf-launch-master.mp4"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --res)     RES="$2"; shift 2 ;;
    --samples) SAMPLES="$2"; shift 2 ;;
    --fps)     FPS="$2"; shift 2 ;;
    --audio)   AUDIO="$2"; shift 2 ;;
    --out)     OUT="$2"; shift 2 ;;
    *) echo "Unknown arg: $1" >&2; exit 1 ;;
  esac
done

WIDTH="${RES%x*}"
HEIGHT="${RES#*x}"
FRAMES_3D=$((34 * FPS))
FRAMES_DIR="frames_${FPS}_${RES}"

echo "==> 1/5 Generating Vane PBR & 3-state eye textures"
python3 blender/make_textures.py

echo "==> 2/5 Building master Blender scene (blender/xf_studio.blend)"
blender --background --python blender/build_scene.py -- --no-render

echo "==> 3/5 Rendering Remotion UI screen plate & end card"
mkdir -p out
pnpm exec remotion render src/index.ts MacBookScreen out/macbook_screen.mp4 --codec h264 --crf 15
pnpm exec remotion render src/index.ts EndCard out/endcard.mp4 --codec h264 --crf 15 --width "$WIDTH" --height "$HEIGHT"

echo "==> 4/5 Rendering ${FRAMES_3D} 3D Cycles frames (${RES} @ ${FPS}fps, ${SAMPLES} spp)"
blender --background blender/xf_studio.blend \
  --python blender/animate_film.py -- \
  --start 1 --end "$FRAMES_3D" --fps "$FPS" --samples "$SAMPLES" --res "$RES" --out-dir "$FRAMES_DIR"

echo "==> 5/5 Stitching 3D cut + EndCard + audio -> ${OUT}"
ffmpeg -y -v error \
  -framerate "$FPS" -i "out/${FRAMES_DIR}/frame_%04d.jpg" \
  -i out/endcard.mp4 \
  -i "$AUDIO" \
  -filter_complex "[0:v]scale=${WIDTH}:${HEIGHT},fps=${FPS},setsar=1,format=yuv420p[v0];[1:v]scale=${WIDTH}:${HEIGHT},fps=${FPS},setsar=1,format=yuv420p[v1];[v0][v1]concat=n=2:v=1:a=0[v]" \
  -map "[v]" -map 2:a \
  -c:v libx264 -profile:v high -level 4.1 -crf 17 -preset slow -pix_fmt yuv420p \
  -c:a aac -b:a 192k -ar 48000 -movflags +faststart -shortest \
  "$OUT"

echo "Done: ${SCRIPT_DIR}/${OUT}"
