#!/usr/bin/env python3
"""Build interactive Pre-Production Review Room for Tailscale preview:
- Real Blender 5.3.0 Cycles stills of Vane (Pass / Warn / Critical)
- Playable 36.0s beat-locked Obsidian_Glass.mp3 audio synced live to the 9-shot storyboard!
"""
import base64
import io
import json
import os
from PIL import Image

LAUNCH_DIR = os.path.dirname(os.path.abspath(__file__))
PREV_DIR = os.path.join(LAUNCH_DIR, "blender", "previews")
AUDIO_PATH = os.path.join(LAUNCH_DIR, "assets", "score-36s.mp3")
OUT_PATH = "/tmp/previews/xf-launch-preprod.html"


def encode_webp(path, max_w=1280, q=88):
    with Image.open(path) as im:
        im = im.convert("RGB")
        if im.width > max_w:
            im = im.resize((max_w, int(im.height * max_w / im.width)), Image.Resampling.LANCZOS)
        buf = io.BytesIO()
        im.save(buf, format="WEBP", quality=q, method=6)
        return "data:image/webp;base64," + base64.b64encode(buf.getvalue()).decode("ascii")


def encode_mp3(path):
    with open(path, "rb") as f:
        return "data:audio/mpeg;base64," + base64.b64encode(f.read()).decode("ascii")


img_pass = encode_webp(os.path.join(PREV_DIR, "blender_vane_pass.png"))
img_warn = encode_webp(os.path.join(PREV_DIR, "blender_vane_warn.png"))
img_crit = encode_webp(os.path.join(PREV_DIR, "blender_vane_critical.png"))
audio_uri = encode_mp3(AUDIO_PATH)

SHOTS = [
    {
        "num": "01", "start": 0.0, "end": 4.0, "bars": "Bars 1–2", "state": "pass",
        "title": "Blind Refactor on Dark Desk",
        "cam": "Slow eased dolly-in · 50mm f/2.0",
        "screen": "Multi-pane coding agent editing feat/orders-v2 (dropping discount_code, adding unfiltered fct_order_items) + open PR.",
        "vane": "Off-screen / silhouette edge; dark ambient pad builds quiet tension.",
    },
    {
        "num": "02", "start": 4.0, "end": 8.0, "bars": "Bars 3–4", "state": "warn",
        "title": "Vane Spots the 1.42 TiB Risk",
        "cam": "Rack focus from screen → foreground Vane",
        "screen": "Unfiltered query & open PR glowing softly in background bokeh.",
        "vane": "Vane glances at screen; brass crown clicks, jewel & visor flip amber (o_ಠ), striped arm dips diagonal.",
    },
    {
        "num": "03", "start": 8.0, "end": 10.0, "bars": "Bar 5 · Breath", "state": "critical",
        "title": "The 2-Second Anticipation Beat",
        "cam": "Tight macro push on Vane's visor & hinge",
        "screen": "Track drops to its natural 2-second quiet hush.",
        "vane": "Eyes narrow into fierce crimson glare; arm cocks slightly before SLAMMING horizontal right on 10.00s drop!",
    },
    {
        "num": "04", "start": 10.0, "end": 14.0, "bars": "Bars 6–7 · DROP", "state": "critical",
        "title": "xf cost — Know the Bill Before You Run",
        "cam": "Hard cut on beat · Dutch-tilt macro screen",
        "screen": "$ xf cost --fail-over 1TB → ⚠ fct_order_items 1.42 TiB [MISSING PARTITION FILTER] → ✗ Gate failed (exit 1).",
        "vane": "Edge-of-frame foreground holding crimson barrier flat horizontal.",
    },
    {
        "num": "05", "start": 14.0, "end": 18.0, "bars": "Bars 8–9", "state": "critical",
        "title": "xf impact & CI PR Gate",
        "cam": "Hard cut · slow lateral pan across PR",
        "screen": "xf check --comment: 🚨 fct_orders drops discount_code → finance.revenue_dashboard (outside project) + inline SQLX notes.",
        "vane": "Crimson LED tip glowing softly in lower-left bokeh.",
    },
    {
        "num": "06", "start": 18.0, "end": 22.0, "bars": "Bars 10–11", "state": "warn",
        "title": "Agents + Humans (xf-checks Skill)",
        "cam": "Hard cut · crisp angled terminal close-up",
        "screen": "Agent runs xf impact --json (\"worst\": \"critical\"), pauses and grills human: [a] Update rpt_promotions [b] Keep [c] Merge → human picks a.",
        "vane": "Visor shifts to focused amber watching the human-in-the-loop decision.",
    },
    {
        "num": "07", "start": 22.0, "end": 26.0, "bars": "Bars 12–13", "state": "pass",
        "title": "xf web — Fix & Live Dry-Run Drop",
        "cam": "Hard cut · macro pan over green-bordered pane",
        "screen": "xf Dark split-pane: WHERE order_date added → live dry-run cost drops 1.42 TiB → 214 GiB green; quick flash of Dependency Graph (M).",
        "vane": "Screen light shifts green across Vane's brass plinth.",
    },
    {
        "num": "08", "start": 26.0, "end": 30.0, "bars": "Bars 14–15", "state": "pass",
        "title": "Gate Pass + Benchmark Receipt",
        "cam": "Cut to Vane hero → cut to ledger bars",
        "screen": "xf check flips exit 0 green → 2s animated benchmark receipt: 5.7 s · 1.000 F1 · $0 CLI gate · 3.38× faster · −85% BQ.",
        "vane": "Barrier arm snaps briskly upright to emerald green ^ ^ with joyful spring overshoot!",
    },
    {
        "num": "09", "start": 30.0, "end": 36.0, "bars": "Bars 16–18 · Finale", "state": "pass",
        "title": "Hero Push-In & End Card Lockup",
        "cam": "Smooth fast push into screen → hard cut 34.0s",
        "screen": "34.0s final hit → pure #0b0d0c: #1a7f37 xf badge + tagline + Dataform · dbt · BigQuery · Databricks · Snowflake + brew install + xf.dataformtools.com.",
        "vane": "Happy calm green beside MacBook as camera dives cleanly into the xf mark.",
    },
]

html = f"""<!doctype html>
<html lang="en" class="dark">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <meta name="preview-type" content="mockup" />
  <title>xf Launch Film — Blender Cycles Stills &amp; 36s Beat Sheet</title>
  <link rel="preconnect" href="https://fonts.googleapis.com" />
  <link rel="preconnect" href="https://fonts.gstatic.com" crossorigin />
  <link href="https://fonts.googleapis.com/css2?family=Geist:wght@400;500;600;700&family=JetBrains+Mono:wght@400;500;600&display=swap" rel="stylesheet" />
  <script src="https://cdn.tailwindcss.com"></script>
  <script>
    tailwind.config = {{
      theme: {{
        extend: {{
          fontFamily: {{
            sans: ['"Geist"', 'system-ui', 'sans-serif'],
            mono: ['"JetBrains Mono"', 'ui-monospace', 'monospace'],
          }},
          colors: {{
            canvas: '#08090a',
            surface: {{ DEFAULT: '#121316', elevated: '#1c1d21', hover: '#222326' }},
            accent: {{ DEFAULT: '#5e6ad2', hover: '#707ee8' }},
            xf: {{ green: '#8fd694', badge: '#1a7f37', amber: '#e3b341', red: '#ff7b72' }},
          }},
        }},
      }},
    }};
  </script>
  <script defer src="https://cdn.jsdelivr.net/npm/alpinejs@3.14.8/dist/cdn.min.js"></script>
  <script src="https://unpkg.com/lucide@latest"></script>
  <style>
    html, body {{ background-color: #08090a; color: #f4f5f6; -webkit-font-smoothing: antialiased; }}
    .specular {{ box-shadow: inset 0 1px 0 0 rgba(255,255,255,0.1), 0 24px 60px -24px rgba(0,0,0,0.85); }}
    .bg-grid {{
      background-image:
        radial-gradient(50% 42% at 50% 0%, rgba(94,106,210,0.12), transparent 72%),
        linear-gradient(rgba(255,255,255,0.022) 1px, transparent 1px),
        linear-gradient(90deg, rgba(255,255,255,0.022) 1px, transparent 1px);
      background-size: 100% 600px, 48px 48px, 48px 48px;
      background-repeat: no-repeat, repeat, repeat;
    }}
    [x-cloak] {{ display: none !important; }}
  </style>
</head>
<body class="bg-canvas bg-grid min-h-screen font-sans" x-data="reviewApp()">

  <header class="sticky top-0 z-40 backdrop-blur-md bg-[#08090a]/80 border-b border-white/[0.08]">
    <div class="max-w-7xl mx-auto px-4 sm:px-6 h-14 flex items-center justify-between gap-3">
      <div class="flex items-center gap-3 min-w-0">
        <span class="w-7 h-7 rounded-[7px] bg-xf-badge flex items-center justify-center font-mono font-bold text-xs text-white shrink-0">xf</span>
        <span class="text-sm font-semibold tracking-tight text-white truncate">Launch Film · Milestone 1 Review</span>
        <span class="hidden sm:inline-flex px-2 py-0.5 rounded-full text-[11px] font-mono text-emerald-300 bg-emerald-500/10 border border-emerald-500/25">Blender 5.3 Cycles · 120 BPM · 36.0s</span>
      </div>
      <div class="flex items-center gap-2 font-mono text-xs text-zinc-400">
        <span x-text="formatTime(t) + ' / 36.0s'"></span>
      </div>
    </div>
  </header>

  <main class="max-w-7xl mx-auto px-4 sm:px-6 pt-6 pb-20 space-y-8">

    <!-- Section 1: Real Blender Cycles Stills -->
    <section class="space-y-4">
      <div class="flex flex-col sm:flex-row sm:items-end justify-between gap-3">
        <div>
          <div class="font-mono text-[11px] text-xf-green uppercase tracking-wider">Real Blender 5.3.0 Cycles Renders · xf_studio.blend</div>
          <h1 class="text-2xl sm:text-3xl font-semibold tracking-[-0.025em] text-white mt-1">
            Vane Hero Model — 3 Guardrail States
          </h1>
          <p class="text-xs sm:text-sm text-zinc-400 mt-1">
            Procedurally modeled &amp; rigged in Blender (<span class="font-mono text-zinc-200">bpy</span>) with AgX lighting, diamond-knurled brass, forest-green plinth inset, curved smoked-glass visor, and live <span class="font-mono text-zinc-200">xf web</span> MacBook Pro bokeh.
          </p>
        </div>

        <div class="inline-flex p-1 rounded-xl bg-surface border border-white/[0.08] self-start">
          <button type="button" @click="activeState = 'pass'"
                  :class="activeState === 'pass' ? 'bg-emerald-500/15 text-emerald-300 border-emerald-500/35' : 'text-zinc-400 border-transparent hover:text-zinc-200'"
                  class="px-3 py-1.5 rounded-lg border text-xs font-mono transition-all">Pass · exit 0</button>
          <button type="button" @click="activeState = 'warn'"
                  :class="activeState === 'warn' ? 'bg-amber-500/15 text-amber-300 border-amber-500/35' : 'text-zinc-400 border-transparent hover:text-zinc-200'"
                  class="px-3 py-1.5 rounded-lg border text-xs font-mono transition-all">Warn · 1.42 TiB</button>
          <button type="button" @click="activeState = 'critical'"
                  :class="activeState === 'critical' ? 'bg-rose-500/15 text-rose-300 border-rose-500/40' : 'text-zinc-400 border-transparent hover:text-zinc-200'"
                  class="px-3 py-1.5 rounded-lg border text-xs font-mono transition-all">Critical · Drop</button>
        </div>
      </div>

      <!-- Large Active Cycles Frame -->
      <div class="rounded-2xl bg-surface border border-white/[0.08] specular overflow-hidden">
        <div class="aspect-video bg-black cursor-zoom-in relative" @click="lightbox = stateImg(activeState)">
          <img :src="stateImg(activeState)" alt="Blender Cycles render of Vane" class="w-full h-full object-cover" />
          <div class="absolute bottom-3 left-3 px-2.5 py-1 rounded-md bg-black/75 backdrop-blur-md border border-white/[0.1] font-mono text-[11px] text-zinc-200">
            Cycles · AgX Medium High Contrast · 50mm f/2.0 · Click to zoom
          </div>
        </div>
        <!-- 3-State Strip -->
        <div class="grid grid-cols-3 gap-2 p-3 bg-[#0e0f12] border-t border-white/[0.08]">
          <template x-for="st in ['pass','warn','critical']" :key="st">
            <button type="button" @click="activeState = st"
                    :class="activeState === st ? 'border-accent ring-1 ring-accent/50 opacity-100' : 'border-white/[0.08] opacity-65 hover:opacity-100'"
                    class="rounded-xl overflow-hidden border bg-black aspect-video relative transition-all">
              <img :src="stateImg(st)" :alt="st" class="w-full h-full object-cover" />
              <span class="absolute bottom-1.5 left-1.5 px-1.5 py-0.5 rounded bg-black/80 font-mono text-[10px] uppercase"
                    :class="st === 'pass' ? 'text-emerald-300' : st === 'warn' ? 'text-amber-300' : 'text-rose-300'"
                    x-text="st"></span>
            </button>
          </template>
        </div>
      </div>
    </section>

    <!-- Section 2: Playable 36.0s Beat-Locked Audio + Live Synced Storyboard -->
    <section class="rounded-2xl bg-surface border border-white/[0.08] specular overflow-hidden">
      <div class="p-5 border-b border-white/[0.08] flex flex-col md:flex-row md:items-center justify-between gap-4">
        <div>
          <div class="font-mono text-[11px] text-accent uppercase tracking-wider">Obsidian_Glass · 36.0s Master Cut (22.05s → 58.05s)</div>
          <h2 class="text-lg font-semibold tracking-tight text-white mt-0.5">Live Beat-Synced 9-Shot Storyboard</h2>
          <p class="text-xs text-zinc-400 mt-0.5">Hit Play — the timeline tracks exact 120 BPM bars (2.0s/bar), switching Vane's state above automatically at the 10.0s drop and 26.0s pass.</p>
        </div>

        <div class="flex items-center gap-3">
          <button type="button" @click="togglePlay()"
                  class="px-4 py-2 rounded-xl bg-accent hover:bg-accent-hover text-white text-xs font-medium flex items-center gap-2 transition-all shadow-sm shrink-0">
            <span x-text="playing ? '❚❚ Pause Score' : '▶ Play 36s Cut'"></span>
          </button>
          <button type="button" @click="seekTo(8.0)"
                  class="px-3 py-2 rounded-xl bg-surface-elevated hover:bg-surface-hover border border-white/[0.08] text-xs font-mono text-zinc-200 transition-all shrink-0">
            Jump to Drop (0:08)
          </button>
        </div>
      </div>

      <!-- Hidden Native Audio + Visual Scrub Bar -->
      <audio x-ref="audio" src="{audio_uri}" preload="auto"
             @timeupdate="onTime()" @ended="playing = false"></audio>

      <div class="px-5 py-3 bg-[#0e0f12] border-b border-white/[0.08] space-y-2">
        <div class="relative h-2.5 rounded-full bg-white/[0.07] overflow-hidden cursor-pointer"
             @click="scrub($event)">
          <!-- Drop marker at 10/36 = 27.78% -->
          <div class="absolute top-0 bottom-0 w-0.5 bg-xf-red z-10" style="left: 27.78%" title="10.0s Drop"></div>
          <!-- End hit marker at 34/36 = 94.44% -->
          <div class="absolute top-0 bottom-0 w-0.5 bg-xf-green z-10" style="left: 94.44%" title="34.0s End Card Hit"></div>
          <div class="h-full bg-gradient-to-r from-accent via-xf-green to-xf-green transition-all duration-75"
               :style="'width:' + (t / 36 * 100) + '%'"></div>
        </div>
        <div class="flex items-center justify-between font-mono text-[10px] text-zinc-500">
          <span>0:00 Ambient Tension</span>
          <span class="text-rose-300">0:10.0 DROP · Arm Slams</span>
          <span class="text-emerald-300">0:26.0 Pass · 0:34.0 End Card</span>
          <span>0:36.0</span>
        </div>
      </div>

      <!-- 9-Shot Grid -->
      <div class="p-4 grid grid-cols-1 md:grid-cols-3 gap-3">
        <template x-for="s in shots" :key="s.num">
          <button type="button" @click="seekTo(s.start)"
                  :class="isShotActive(s) ? 'bg-accent/15 border-accent ring-1 ring-accent/40' : 'bg-canvas/70 border-white/[0.07] hover:border-white/20'"
                  class="text-left rounded-xl p-3.5 border transition-all space-y-2">
            <div class="flex items-center justify-between gap-2">
              <span class="font-mono text-[11px] text-zinc-300" x-text="s.num + ' · ' + formatTime(s.start) + '–' + formatTime(s.end)"></span>
              <span class="px-1.5 py-0.5 rounded font-mono text-[10px]"
                    :class="s.state === 'pass' ? 'bg-emerald-500/15 text-emerald-300' : s.state === 'warn' ? 'bg-amber-500/15 text-amber-300' : 'bg-rose-500/15 text-rose-300'"
                    x-text="s.bars"></span>
            </div>
            <div class="text-xs font-semibold text-white" x-text="s.title"></div>
            <div class="text-[11px] font-mono text-zinc-500" x-text="s.cam"></div>
            <p class="text-[11px] text-zinc-300 leading-relaxed"><span class="text-zinc-500">Screen:</span> <span x-text="s.screen"></span></p>
            <p class="text-[11px] text-zinc-400 leading-relaxed"><span class="text-zinc-500">Vane:</span> <span x-text="s.vane"></span></p>
          </button>
        </template>
      </div>
    </section>

  </main>

  <!-- Fullscreen Zoom Modal -->
  <div x-show="lightbox" x-cloak @click="lightbox = null"
       class="fixed inset-0 z-50 bg-black/92 backdrop-blur-md flex items-center justify-center p-4">
    <img :src="lightbox" alt="Zoomed Cycles render" class="max-w-6xl w-full max-h-[88vh] object-contain rounded-2xl border border-white/[0.12]" @click.stop />
  </div>

  <script>
    const IMGS = {{ pass: {json.dumps(img_pass)}, warn: {json.dumps(img_warn)}, critical: {json.dumps(img_crit)} }};
    const SHOTS = {json.dumps(SHOTS)};
    function reviewApp() {{
      return {{
        shots: SHOTS,
        activeState: 'pass',
        playing: false,
        t: 0,
        lightbox: null,
        stateImg(st) {{ return IMGS[st] || IMGS.pass; }},
        formatTime(sec) {{
          const s = Math.floor(sec);
          const d = Math.floor((sec - s) * 10);
          return `0:${{String(s).padStart(2,'0')}}.${{d}}`;
        }},
        isShotActive(s) {{ return this.t >= s.start && this.t < s.end; }},
        togglePlay() {{
          const a = this.$refs.audio;
          if (!a) return;
          if (a.paused) {{ a.play(); this.playing = true; }}
          else {{ a.pause(); this.playing = false; }}
        }},
        seekTo(sec) {{
          const a = this.$refs.audio;
          if (!a) return;
          a.currentTime = sec;
          this.t = sec;
          this.syncStateFromTime();
          if (a.paused) {{ a.play(); this.playing = true; }}
        }},
        scrub(e) {{
          const rect = e.currentTarget.getBoundingClientRect();
          const frac = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
          this.seekTo(frac * 36.0);
        }},
        onTime() {{
          const a = this.$refs.audio;
          if (!a) return;
          this.t = a.currentTime;
          this.syncStateFromTime();
        }},
        syncStateFromTime() {{
          const hit = this.shots.find(s => this.t >= s.start && this.t < s.end);
          if (hit) this.activeState = hit.state;
        }},
      }};
    }}
  </script>
</body>
</html>
"""

os.makedirs(os.path.dirname(OUT_PATH), exist_ok=True)
with open(OUT_PATH, "w", encoding="utf-8") as f:
    f.write(html)
print(f"Wrote {OUT_PATH} ({os.path.getsize(OUT_PATH) / 1024:.1f} KB)")
