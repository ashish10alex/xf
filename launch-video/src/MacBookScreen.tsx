import React from 'react';
import { AbsoluteFill, interpolate, spring, staticFile, useCurrentFrame } from 'remotion';

const fontCss = `
@font-face {
  font-family: "Martian Mono";
  src: url("${staticFile('fonts/martian-mono.woff2')}") format("woff2");
  font-weight: 100 800;
}
@font-face {
  font-family: "Fragment Mono";
  src: url("${staticFile('fonts/fragment-mono.woff2')}") format("woff2");
  font-weight: 400;
}
@font-face {
  font-family: "Newsreader Display";
  src: url("${staticFile('fonts/newsreader-display-italic.woff2')}") format("woff2");
  font-weight: 400;
  font-style: italic;
}
`;

const C = {
  bg: '#0c0e0d',
  panel: '#111513',
  surface: '#161b18',
  rule: '#262e29',
  fg: '#edf3ee',
  dim: '#859188',
  green: '#8fd694',
  badge: '#1a7f37',
  amber: '#e3b341',
  red: '#ff7b72',
  cyan: '#79c0ff',
  purple: '#d2a8ff',
};

const MenuBar: React.FC<{ app: string; right?: string }> = ({ app, right = 'feat/orders-v2 · analytics-prod' }) => (
  <div
    style={{
      height: 46,
      backgroundColor: '#090b0a',
      borderBottom: `1px solid ${C.rule}`,
      display: 'flex',
      alignItems: 'center',
      justifyContent: 'space-between',
      padding: '0 26px',
      fontFamily: '"Fragment Mono", monospace',
      fontSize: 17,
      color: C.dim,
    }}
  >
    <div style={{ display: 'flex', alignItems: 'center', gap: 14 }}>
      <div style={{ display: 'flex', gap: 8 }}>
        <span style={{ width: 12, height: 12, borderRadius: 99, backgroundColor: '#ff5f56' }} />
        <span style={{ width: 12, height: 12, borderRadius: 99, backgroundColor: '#ffbd2e' }} />
        <span style={{ width: 12, height: 12, borderRadius: 99, backgroundColor: '#27c93f' }} />
      </div>
      <span style={{ color: C.fg, fontWeight: 600 }}>{app}</span>
    </div>
    <span>{right}</span>
  </div>
);

/**
 * 0:00 - 0:10.04 (frames 0..240 @ 24fps):
 * v4 Opening: face-on readable Pull Request creation on the laptop (0:00-0:04):
 * user types the PR title, page shows "No cost or lineage gate yet", and cursor
 * glides down toward "Merge pull request" right as Vane pops up at 0:04 to inspect & block it!
 */
const BackgroundRefactorScreen: React.FC<{ f: number }> = ({ f }) => {
  const prTitleFull = 'Refactor fct_orders & fct_order_items';
  const typedLen = Math.min(prTitleFull.length, Math.max(0, Math.floor((f - 4) * 1.05)));
  const titleDone = typedLen >= prTitleFull.length;
  const caretOn = !titleDone && Math.floor(f / 5) % 2 === 0;

  // Cursor moves smoothly from the PR title input (right pane top) down onto "Merge pull request" (f 44..88)
  const moveT = interpolate(f, [44, 86], [0, 1], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });
  const easeT = moveT * moveT * (3 - 2 * moveT);
  const cursorX = interpolate(easeT, [0, 1], [1220, 1185]);
  const cursorY = interpolate(easeT, [0, 1], [295, 760]);
  const cursorOp = interpolate(f, [40, 46], [0, 1], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });
  const hoveringMerge = f >= 80;
  const pulse = Math.sin(f * 0.28) > 0 ? 1 : 0.65;

  return (
    <div style={{ position: 'relative', flex: 1, padding: '32px 42px', display: 'grid', gridTemplateColumns: '1.08fr 0.92fr', gap: 24, fontFamily: '"Fragment Mono", monospace' }}>
      {/* Left: SQLX Diff Preview */}
      <div style={{ backgroundColor: '#0f1311', border: `1px solid ${C.rule}`, borderRadius: 14, padding: '26px 30px', display: 'flex', flexDirection: 'column', gap: 16, fontSize: 25, lineHeight: 1.5 }}>
        <div style={{ color: C.amber, fontSize: 20 }}>● definitions/marts/fct_orders.sqlx</div>
        <div style={{ color: C.red, backgroundColor: 'rgba(255,123,114,0.16)', padding: '8px 14px', borderRadius: 8 }}>
          -  o.discount_code,
        </div>
        <div style={{ color: C.red, backgroundColor: 'rgba(255,123,114,0.14)', padding: '8px 14px', borderRadius: 8 }}>
          -  CAST(o.order_total AS FLOAT64)
        </div>
        <div style={{ color: C.green, backgroundColor: 'rgba(143,214,148,0.12)', padding: '8px 14px', borderRadius: 8 }}>
          +  CAST(o.order_total AS NUMERIC)
        </div>
        <div style={{ marginTop: 14, color: C.amber, backgroundColor: 'rgba(227,179,65,0.14)', padding: '12px 16px', borderRadius: 8, fontSize: 22 }}>
          FROM ${'{'}ref(&quot;order_lines&quot;){'}'} -- 1.39 TiB full scan
        </div>
      </div>

      {/* Right: Open Pull Request Form -> Ready to Merge */}
      <div style={{ backgroundColor: '#0f1311', border: `1px solid ${C.rule}`, borderRadius: 14, padding: '26px 30px', display: 'flex', flexDirection: 'column', justifyContent: 'space-between', fontSize: 24 }}>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
            <span style={{ color: C.purple, fontSize: 20 }}>● Open Pull Request #418</span>
            <span style={{ fontSize: 17, color: C.dim }}>feat/orders-v2 → main</span>
          </div>

          {/* Interactive PR Title Input Box */}
          <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            <div style={{ fontSize: 16, color: C.dim }}>Title</div>
            <div
              style={{
                padding: '14px 18px',
                borderRadius: 10,
                backgroundColor: '#0a0d0b',
                border: `2px solid ${!titleDone ? C.cyan : C.rule}`,
                color: C.fg,
                fontSize: 23,
                fontWeight: 700,
                minHeight: 62,
                display: 'flex',
                alignItems: 'center',
                boxShadow: !titleDone ? '0 0 24px rgba(121, 192, 255, 0.14)' : 'none',
              }}
            >
              <span>{prTitleFull.slice(0, typedLen)}</span>
              {caretOn && <span style={{ display: 'inline-block', width: 3, height: 26, backgroundColor: C.cyan, marginLeft: 3 }} />}
            </div>
          </div>

          <div style={{ color: C.dim, fontSize: 19, marginTop: 4 }}>
            4 models changed · agents ready to merge
          </div>

          {/* Warning status box highlighting missing gate */}
          <div
            style={{
              marginTop: 6,
              padding: '14px 18px',
              borderRadius: 10,
              backgroundColor: 'rgba(255, 123, 114, 0.10)',
              border: '1px solid rgba(255, 123, 114, 0.35)',
              color: C.red,
              fontSize: 21,
              fontWeight: 600,
              display: 'flex',
              alignItems: 'center',
              gap: 10,
            }}
          >
            <span>⚠</span>
            <span>No cost or lineage gate yet</span>
          </div>
        </div>

        <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
          <div
            style={{
              padding: '18px 24px',
              borderRadius: 10,
              backgroundColor: hoveringMerge ? '#2ea043' : '#238636',
              color: '#fff',
              fontSize: 27,
              fontWeight: 700,
              textAlign: 'center',
              opacity: hoveringMerge ? 1 : 0.85 + 0.15 * pulse,
              boxShadow: hoveringMerge ? '0 0 34px rgba(46, 160, 67, 0.55), inset 0 0 0 2px rgba(255,255,255,0.35)' : 'none',
              transform: hoveringMerge ? 'scale(1.015)' : 'scale(1)',
            }}
          >
            Merge pull request
          </div>
          <div style={{ color: C.dim, fontSize: 19, textAlign: 'center' }}>
            Deploys straight to analytics-prod
          </div>
        </div>
      </div>

      {/* Crisp macOS Pointer Cursor gliding toward Merge pull request */}
      {cursorOp > 0 && (
        <svg
          width="42"
          height="42"
          viewBox="0 0 28 28"
          style={{
            position: 'absolute',
            left: cursorX,
            top: cursorY,
            opacity: cursorOp,
            filter: 'drop-shadow(0 4px 10px rgba(0,0,0,0.65))',
            pointerEvents: 'none',
          }}
        >
          <path
            d="M4 2 L4 23 L9.5 17.8 L13.6 25.4 L17.0 23.6 L12.9 16.0 L20.2 16.0 Z"
            fill="#ffffff"
            stroke="#0b0d0c"
            strokeWidth="2"
            strokeLinejoin="round"
          />
        </svg>
      )}
    </div>
  );
};

/**
 * 0:10.04 - 0:14.05 (frames 241..336 @ 24fps, 96 frames = 4.0s):
 * xf cost --fail-over 1TB — starts right on the 10.04s drop as camera sweeps from Vane onto screen!
 */
const CostScene: React.FC<{ f: number }> = ({ f }) => {
  const rows = [
    {
      mark: '⚠', col: C.amber, name: 'fct_order_items',
      main: '—', branch: '1.42 TiB   $8.87', delta: 'new',
      warn: '[MISSING PARTITION FILTER]',
      highlight: true,
    },
    { mark: '✓', col: C.green, name: 'fct_orders', main: '310.20 GiB', branch: '214.08 GiB   $1.31', delta: '-96.12 GiB', warn: '' },
    { mark: '✓', col: C.green, name: 'agg_daily_revenue', main: ' 25.75 GiB', branch: ' 38.50 GiB   $0.24', delta: '+12.75 GiB', warn: '' },
    { mark: '✓', col: C.green, name: 'dim_customers', main: '  4.67 GiB', branch: '  4.67 GiB   $0.03', delta: '      0 B', warn: '' },
  ];

  // Fast crisp snap so everything is legible by the time camera locks onto screen at f=28 (11.2s)
  const cmdFull = 'xf cost --fail-over 1TiB';
  const cmdChars = Math.min(cmdFull.length, Math.floor(f * 2.5));
  const cmd = cmdFull.slice(0, cmdChars);
  const gateShow = f >= 34;
  const gatePulse = 0.85 + 0.15 * Math.sin((f - 34) * 0.4);

  return (
    <div style={{ flex: 1, padding: '42px 54px', fontFamily: '"Fragment Mono", monospace', display: 'flex', flexDirection: 'column', gap: 18 }}>
      <div style={{ fontSize: 36, color: C.fg, display: 'flex', alignItems: 'center', gap: 16 }}>
        <span style={{ color: C.green }}>$</span>
        <span>{cmd}</span>
      </div>

      {f >= 8 && (
        <div style={{ fontSize: 22, color: C.dim }}>
          <span style={{ color: C.fg, fontWeight: 700 }}>4 changed actions</span> in feat/orders-v2 vs origin/main ·{' '}
          <span style={{ color: C.green }}>$0 dry run (analytics-prod)</span>
        </div>
      )}

      <div style={{ marginTop: 10, display: 'flex', flexDirection: 'column', gap: 14 }}>
        {f >= 12 && (
          <div style={{ display: 'grid', gridTemplateColumns: '42px 290px 175px 285px 185px 1fr', fontSize: 18, color: C.dim, paddingBottom: 8, borderBottom: `1px solid ${C.rule}` }}>
            <span />
            <span>marts.</span>
            <span>origin/main</span>
            <span>feat/orders-v2</span>
            <span>change</span>
            <span />
          </div>
        )}

        {rows.map((r, i) => {
          const appear = 14 + i * 4;
          if (f < appear) return null;
          const op = interpolate(f, [appear, appear + 4], [0, 1], { extrapolateRight: 'clamp' });
          return (
            <div
              key={r.name}
              style={{
                opacity: op,
                display: 'grid',
                gridTemplateColumns: '42px 290px 175px 285px 185px 1fr',
                alignItems: 'center',
                fontSize: 23,
                padding: r.highlight ? '15px 14px' : '6px 14px',
                marginLeft: -14,
                marginRight: -14,
                borderRadius: 10,
                backgroundColor: r.highlight ? 'rgba(227, 179, 65, 0.14)' : 'transparent',
                border: r.highlight ? '1px solid rgba(227, 179, 65, 0.42)' : '1px solid transparent',
              }}
            >
              <span style={{ color: r.col, fontWeight: 700 }}>{r.mark}</span>
              <span style={{ color: C.fg, fontWeight: r.highlight ? 700 : 400 }}>{r.name}</span>
              <span style={{ color: C.dim }}>{r.main}</span>
              <span style={{ color: r.highlight ? C.amber : C.fg, fontWeight: r.highlight ? 700 : 400 }}>{r.branch}</span>
              <span style={{ color: r.delta === 'new' ? C.cyan : r.delta.startsWith('-') ? C.green : C.dim }}>{r.delta}</span>
              <span style={{ color: C.amber, fontSize: 18, fontWeight: 700 }}>{r.warn}</span>
            </div>
          );
        })}

        {f >= 30 && (
          <div style={{ display: 'grid', gridTemplateColumns: '42px 290px 175px 285px 185px 1fr', fontSize: 26, fontWeight: 700, paddingTop: 14, borderTop: `1px solid ${C.rule}` }}>
            <span />
            <span style={{ color: C.fg }}>total</span>
            <span style={{ color: C.dim }}>340.62 GiB</span>
            <span style={{ color: C.fg }}>1.67 TiB   $10.45</span>
            <span style={{ color: C.red }}>+1.34 TiB</span>
            <span style={{ color: C.red }}>+$8.37 / run</span>
          </div>
        )}
      </div>

      {gateShow && (
        <div
          style={{
            marginTop: 'auto',
            padding: '22px 28px',
            borderRadius: 14,
            backgroundColor: 'rgba(255, 123, 114, 0.16)',
            border: '2px solid rgba(255, 123, 114, 0.7)',
            color: C.red,
            fontSize: 29,
            fontWeight: 700,
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            opacity: gatePulse,
          }}
        >
          <span>✗ Gate failed: 1.67 TiB exceeds the limit of 1.00 TiB</span>
          <span style={{ fontSize: 21, padding: '6px 14px', borderRadius: 8, backgroundColor: 'rgba(255,123,114,0.24)' }}>exit 1</span>
        </div>
      )}
    </div>
  );
};

/**
 * 0:14.05 - 0:18.08 (frames 337..433 @ 24fps, 97 frames = 4.0s):
 * xf check --comment PR Report & Inline Notes
 */
const ImpactPRScene: React.FC<{ f: number }> = ({ f }) => {
  const noteSlide = interpolate(f, [20, 34], [36, 0], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });
  const noteOp = interpolate(f, [20, 32], [0, 1], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });

  return (
    <div style={{ flex: 1, padding: '36px 52px', fontFamily: '"Fragment Mono", monospace', display: 'flex', flexDirection: 'column', gap: 20 }}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 16 }}>
          <span style={{ width: 44, height: 44, borderRadius: 10, backgroundColor: C.badge, color: '#fff', display: 'flex', alignItems: 'center', justifyContent: 'center', fontWeight: 700, fontSize: 22 }}>
            xf
          </span>
          <div>
            <div style={{ fontSize: 28, color: C.fg, fontWeight: 700 }}>xf check · Pull Request #418</div>
            <div style={{ fontSize: 18, color: C.dim }}>feat/orders-v2 → main · Dataplex column lineage + dry-run verification</div>
          </div>
        </div>
        <div style={{ padding: '10px 20px', borderRadius: 99, backgroundColor: 'rgba(255,123,114,0.18)', border: '1px solid rgba(255,123,114,0.6)', color: C.red, fontSize: 21, fontWeight: 700 }}>
          ✗ Blocked · 1 Critical
        </div>
      </div>

      <div style={{ backgroundColor: C.panel, border: `1px solid ${C.rule}`, borderRadius: 14, overflow: 'hidden' }}>
        <div style={{ padding: '14px 24px', borderBottom: `1px solid ${C.rule}`, backgroundColor: C.surface, display: 'grid', gridTemplateColumns: '64px 235px 380px 1fr', fontSize: 18, color: C.dim }}>
          <span>Mark</span>
          <span>Model</span>
          <span>Schema Change</span>
          <span>Who Breaks (Downstream Readers)</span>
        </div>

        <div style={{ padding: '22px 24px', borderBottom: `1px solid ${C.rule}`, backgroundColor: 'rgba(255,123,114,0.09)', display: 'grid', gridTemplateColumns: '64px 235px 380px 1fr', alignItems: 'start', fontSize: 22, lineHeight: 1.5 }}>
          <span style={{ fontSize: 28 }}>🚨</span>
          <span style={{ color: C.fg, fontWeight: 700 }}>fct_orders</span>
          <span style={{ color: C.red }}>
            drops <b>discount_code</b>
            <br />
            <span style={{ color: '#f0c451', fontSize: 22, fontWeight: 600, letterSpacing: '0.015em' }}>retypes order_total</span>
          </span>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
            <div style={{ color: C.fg }}>
              <b style={{ color: C.red }}>finance.revenue_dashboard</b>{' '}
              <span style={{ fontSize: 16, padding: '2px 8px', borderRadius: 6, backgroundColor: 'rgba(255,123,114,0.22)', color: C.red }}>outside the project</span>
            </div>
            <div style={{ color: C.fg }}>
              <b style={{ color: C.red }}>rpt_promotions</b>{' '}
              <span style={{ fontSize: 17, color: C.dim }}>· dry run fails (Unrecognized name)</span>
            </div>
          </div>
        </div>

        {f >= 12 && (
          <div style={{ padding: '18px 24px', display: 'grid', gridTemplateColumns: '64px 235px 380px 1fr', alignItems: 'center', fontSize: 21 }}>
            <span style={{ fontSize: 26 }}>⚠️</span>
            <span style={{ color: C.fg, fontWeight: 600 }}>dim_customers</span>
            <span style={{ color: C.amber }}>customer_since: TIMESTAMP → DATE</span>
            <span style={{ color: C.dim }}>rpt_cohorts · derived · not changed here</span>
          </div>
        )}
      </div>

      <div style={{ opacity: noteOp, transform: `translateY(${noteSlide}px)`, display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 18, marginTop: 'auto' }}>
        <div style={{ padding: '20px 24px', borderRadius: 12, backgroundColor: 'rgba(255,123,114,0.12)', borderLeft: `5px solid ${C.red}`, border: `1px solid rgba(255,123,114,0.4)` }}>
          <div style={{ fontSize: 20, color: C.red, fontWeight: 700 }}>Dropped column still read</div>
          <div style={{ fontSize: 17, color: C.cyan, marginTop: 4 }}>definitions/marts/fct_orders.sqlx:41</div>
          <div style={{ fontSize: 18, color: C.fg, marginTop: 8 }}>discount_code is read by finance.revenue_dashboard &amp; rpt_promotions.</div>
        </div>
        <div style={{ padding: '20px 24px', borderRadius: 12, backgroundColor: 'rgba(227,179,65,0.11)', borderLeft: `5px solid ${C.amber}`, border: `1px solid rgba(227,179,65,0.4)` }}>
          <div style={{ fontSize: 20, color: C.amber, fontWeight: 700 }}>No partition filter</div>
          <div style={{ fontSize: 17, color: C.cyan, marginTop: 4 }}>definitions/marts/fct_order_items.sqlx:19</div>
          <div style={{ fontSize: 18, color: C.fg, marginTop: 8 }}>Reads staging.order_lines without order_date (1.42 TiB).</div>
        </div>
      </div>
    </div>
  );
};

/**
 * 0:18.08 - 0:22.06 (frames 434..529 @ 24fps, 96 frames = 4.0s):
 * DE-CLUTTERED Agent Fix Prompt (v2 Fix #5: raw JSON removed, zoomed cleanly on the fix prompt,
 * option [b] wording crisp and typo-free!)
 */
const AgentGrillScene: React.FC<{ f: number }> = ({ f }) => {
  const picked = f >= 54;
  const pop = spring({ frame: f, fps: 24, config: { damping: 15, stiffness: 180 } });
  const selectPop = picked ? spring({ frame: f - 54, fps: 24, config: { damping: 14, stiffness: 220 } }) : 0;

  return (
    <div style={{ flex: 1, padding: '48px 64px', fontFamily: '"Fragment Mono", monospace', display: 'flex', flexDirection: 'column', justifyContent: 'center', gap: 26 }}>
      {/* Top status bar */}
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 14 }}>
          <span style={{ padding: '8px 16px', borderRadius: 10, backgroundColor: 'rgba(255,123,114,0.18)', border: '1px solid rgba(255,123,114,0.55)', color: C.red, fontSize: 20, fontWeight: 700 }}>
            CRITICAL IMPACT
          </span>
          <span style={{ fontSize: 22, color: C.dim }}>Agent paused before editing</span>
        </div>
        <span style={{ fontSize: 20, padding: '8px 16px', borderRadius: 10, backgroundColor: C.surface, border: `1px solid ${C.rule}`, color: C.green }}>
          xf-checks Skill
        </span>
      </div>

      {/* Focused, Clean Human-in-the-Loop Fix Card */}
      <div
        style={{
          transform: `scale(${0.95 + 0.05 * pop})`,
          padding: '38px 42px',
          borderRadius: 20,
          backgroundColor: '#111713',
          border: `2px solid ${picked ? C.green : C.amber}`,
          boxShadow: picked ? '0 0 70px rgba(143,214,148,0.18)' : '0 0 55px rgba(227,179,65,0.12)',
          display: 'flex',
          flexDirection: 'column',
          gap: 22,
        }}
      >
        <div style={{ fontSize: 32, color: C.fg, fontWeight: 700, lineHeight: 1.35 }}>
          <span style={{ color: C.amber, marginRight: 14 }}>?</span>
          <span style={{ color: C.cyan }}>fct_orders</span> drops{' '}
          <span style={{ color: C.red }}>discount_code</span>, breaking 2 readers:
        </div>

        <div style={{ display: 'flex', gap: 16, flexWrap: 'wrap' }}>
          <span style={{ fontSize: 20, padding: '8px 16px', borderRadius: 8, backgroundColor: 'rgba(255,123,114,0.14)', border: '1px solid rgba(255,123,114,0.4)', color: C.red }}>
            finance.revenue_dashboard · outside the project
          </span>
          <span style={{ fontSize: 20, padding: '8px 16px', borderRadius: 8, backgroundColor: 'rgba(255,123,114,0.14)', border: '1px solid rgba(255,123,114,0.4)', color: C.red }}>
            rpt_promotions · dry run fails
          </span>
        </div>

        {/* Clean a / b / c decision options */}
        <div style={{ display: 'flex', flexDirection: 'column', gap: 14, marginTop: 8 }}>
          <div
            style={{
              padding: '20px 26px',
              borderRadius: 12,
              backgroundColor: picked ? 'rgba(143, 214, 148, 0.24)' : 'rgba(143, 214, 148, 0.10)',
              border: `2px solid ${picked ? C.green : 'rgba(143,214,148,0.4)'}`,
              fontSize: 26,
              color: C.green,
              fontWeight: 700,
              display: 'flex',
              justifyContent: 'space-between',
              alignItems: 'center',
              transform: `scale(${1 + 0.015 * selectPop})`,
            }}
          >
            <span>▸ [a] Keep discount_code &amp; update rpt_promotions</span>
            {picked && (
              <span style={{ padding: '4px 14px', borderRadius: 8, backgroundColor: C.badge, color: '#fff', fontSize: 21 }}>
                ✓ Approved
              </span>
            )}
          </div>

          <div style={{ padding: '14px 26px', borderRadius: 10, backgroundColor: 'rgba(255,255,255,0.02)', fontSize: 24, color: C.dim }}>
            &nbsp;&nbsp;[b] Keep discount_code until finance migrates
          </div>
          <div style={{ padding: '14px 26px', borderRadius: 10, backgroundColor: 'rgba(255,255,255,0.02)', fontSize: 24, color: C.dim }}>
            &nbsp;&nbsp;[c] Merge and notify dashboard owners
          </div>
        </div>
      </div>
    </div>
  );
};

/**
 * 0:22.06 - 0:26.08 (frames 530..625 @ 24fps, 96 frames = 4.0s):
 * xf web (xf Dark) live edit + dry-run cost drop (1.39 TiB -> 18.42 GiB, $8.87 -> $0.11)!
 */
const XfWebScene: React.FC<{ f: number }> = ({ f }) => {
  const filterLine = 'WHERE order_date >= DATE_SUB(CURRENT_DATE(), INTERVAL 30 DAY)';
  const typed = Math.min(filterLine.length, Math.max(0, Math.floor((f - 6) * 1.7)));
  const fixed = f >= 48;
  const gib = fixed
    ? interpolate(f, [48, 66], [1423, 18.42], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' })
    : 1423;
  const usd = fixed
    ? interpolate(f, [48, 66], [8.87, 0.11], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' })
    : 8.87;
  const costLabel = gib > 500 ? `${(gib / 1024).toFixed(2)} TiB` : `${gib.toFixed(2)} GiB`;

  return (
    <div style={{ flex: 1, display: 'flex', flexDirection: 'column', padding: 18, gap: 14, fontFamily: '"Fragment Mono", monospace' }}>
      <div style={{ flex: 1, display: 'grid', gridTemplateColumns: '1.05fr 1fr', gap: 16 }}>
        {/* Left: SQLX Source Editor */}
        <div style={{ backgroundColor: C.bg, border: `1px solid ${C.rule}`, borderRadius: 12, padding: '20px 24px', display: 'flex', flexDirection: 'column', gap: 8, fontSize: 21, lineHeight: 1.55 }}>
          <div style={{ fontSize: 16, color: C.dim, borderBottom: `1px solid ${C.rule}`, paddingBottom: 10, marginBottom: 6 }}>
            definitions/marts/fct_order_items.sqlx
          </div>
          <div><span style={{ color: C.red }}>config</span> {'{'}</div>
          <div style={{ paddingLeft: 24 }}>type: <span style={{ color: C.cyan }}>&quot;table&quot;</span>, tags: [<span style={{ color: C.cyan }}>&quot;marts&quot;</span>],</div>
          <div style={{ paddingLeft: 24 }}>bigquery: {'{'} partitionBy: <span style={{ color: C.cyan }}>&quot;order_date&quot;</span> {'}'}</div>
          <div>{'}'}</div>
          <div style={{ marginTop: 10 }}><span style={{ color: C.red }}>SELECT</span></div>
          <div style={{ paddingLeft: 24 }}>order_id, product_id, order_date,</div>
          <div style={{ paddingLeft: 24 }}>quantity * unit_price <span style={{ color: C.red }}>AS</span> line_total</div>
          <div><span style={{ color: C.red }}>FROM</span> ${'{'}<span style={{ color: C.purple }}>ref</span>(<span style={{ color: C.cyan }}>&quot;staging&quot;</span>, <span style={{ color: C.cyan }}>&quot;order_lines&quot;</span>){'}'}</div>
          <div
            style={{
              marginTop: 6,
              padding: '10px 14px',
              borderRadius: 8,
              backgroundColor: 'rgba(143, 214, 148, 0.16)',
              borderLeft: `4px solid ${C.green}`,
              color: C.green,
              fontSize: 20,
            }}
          >
            {filterLine.slice(0, typed)}
            {typed < filterLine.length && <span style={{ backgroundColor: C.green, color: C.bg }}> </span>}
          </div>
        </div>

        {/* Right: Signature Green-Bordered xf web Actions & Live Dry Run Pane */}
        <div
          style={{
            backgroundColor: C.bg,
            border: `2px solid ${fixed ? C.green : C.amber}`,
            borderRadius: 12,
            padding: '20px 24px',
            display: 'flex',
            flexDirection: 'column',
            gap: 16,
            boxShadow: fixed ? '0 0 46px rgba(143,214,148,0.18)' : '0 0 38px rgba(227,179,65,0.14)',
          }}
        >
          <div style={{ fontSize: 18, color: fixed ? C.green : C.amber, fontWeight: 700 }}>
            actions · definitions/marts/fct_order_items.sqlx
          </div>

          <div style={{ padding: '18px 20px', borderRadius: 10, backgroundColor: C.surface, border: `1px solid ${C.rule}`, display: 'flex', flexDirection: 'column', gap: 10 }}>
            <div style={{ fontSize: 20, color: C.fg, fontWeight: 700 }}>
              <span style={{ color: C.cyan, marginRight: 10 }}>▸ TABLE</span>
              analytics-prod.marts.fct_order_items
            </div>
            <div style={{ display: 'flex', alignItems: 'baseline', gap: 16, marginTop: 6 }}>
              <span style={{ fontSize: 18, color: C.dim }}>dry run</span>
              <span style={{ fontSize: 42, fontWeight: 700, color: fixed ? C.green : C.amber }}>
                {costLabel}
              </span>
              <span style={{ fontSize: 28, color: fixed ? C.green : C.dim }}>
                ${usd.toFixed(2)}
              </span>
            </div>
            <div style={{ fontSize: 19, color: fixed ? C.green : C.amber, fontWeight: 600 }}>
              {fixed ? '✓ Partition pruned on order_date (−98.7% scan)' : '⚠ MISSING PARTITION FILTER: order_date'}
            </div>
          </div>

          <div style={{ display: 'flex', gap: 18, fontSize: 18, color: C.dim, borderBottom: `1px solid ${C.rule}`, paddingBottom: 8 }}>
            <span style={{ color: C.fg, borderBottom: `2px solid ${C.green}`, paddingBottom: 6 }}>sql</span>
            <span>columns</span>
            <span style={{ color: C.cyan }}>lineage ↑1 ↓3</span>
          </div>

          <div style={{ fontSize: 18, color: C.dim, lineHeight: 1.55 }}>
            <div>-- compiled BigQuery SQL</div>
            <div style={{ color: C.fg }}>SELECT order_id, product_id, order_date, ...</div>
            <div style={{ color: C.fg }}>FROM `analytics-prod.staging.order_lines`</div>
            {fixed && <div style={{ color: C.green }}>WHERE order_date &gt;= DATE_SUB(CURRENT_DATE(), INTERVAL 30 DAY)</div>}
          </div>
        </div>
      </div>

      <div style={{ height: 42, display: 'flex', alignItems: 'center', justifyContent: 'space-between', fontSize: 16, padding: '0 8px' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 14 }}>
          <span style={{ backgroundColor: C.green, color: '#08130b', padding: '4px 10px', borderRadius: 4, fontWeight: 700 }}>DATAFORM</span>
          <span style={{ color: C.fg }}>⎇ feat/orders-v2 vs main · 20 actions · compiled (0.9s)</span>
        </div>
        <span style={{ color: C.green }}>xf Dark · 127.0.0.1</span>
      </div>
    </div>
  );
};

/**
 * 0:26.08 - 0:28.08 (frames 626..673 @ 24fps, 48 frames = 2.0s):
 * Gate Flips Green (exit 0) behind smiling Vane!
 */
const GatePassScene: React.FC<{ f: number }> = ({ f }) => {
  const pop = spring({ frame: f, fps: 24, config: { damping: 14, stiffness: 190 } });
  return (
    <div style={{ flex: 1, padding: '64px 76px', fontFamily: '"Fragment Mono", monospace', display: 'flex', flexDirection: 'column', justifyContent: 'center', gap: 26 }}>
      <div style={{ fontSize: 32, color: C.fg }}>
        <span style={{ color: C.green }}>$</span> xf check --fail-on critical --fail-over 1TiB
      </div>

      <div
        style={{
          transform: `scale(${0.92 + 0.08 * pop})`,
          padding: '36px 40px',
          borderRadius: 18,
          backgroundColor: 'rgba(143, 214, 148, 0.14)',
          border: `2px solid ${C.green}`,
          display: 'flex',
          flexDirection: 'column',
          gap: 18,
          boxShadow: '0 0 85px rgba(143, 214, 148, 0.22)',
        }}
      >
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
          <span style={{ fontSize: 42, fontWeight: 700, color: C.green }}>✓ All pre-merge gates passed</span>
          <span style={{ fontSize: 24, padding: '8px 18px', borderRadius: 10, backgroundColor: C.badge, color: '#fff', fontWeight: 700 }}>exit 0</span>
        </div>
        <div style={{ fontSize: 24, color: C.fg }}>✓ xf cost · 275.67 GiB · $1.68 (−64.95 GiB vs main)</div>
        <div style={{ fontSize: 24, color: C.fg }}>✓ xf impact · 0 critical · all readers verified</div>
      </div>
    </div>
  );
};

/**
 * 0:28.08 - 0:30.08 (frames 674..721 @ 24fps, 48 frames = 2.0s):
 * Animated Benchmark Receipt
 */
const BenchmarkScene: React.FC<{ f: number }> = ({ f }) => {
  const prog = interpolate(f, [2, 26], [0, 1], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });
  const rows = [
    { name: 'xf impact CLI (CI gate)', badge: '1.000 F1 · $0', fromW: 10, toW: 4, label: '5.7 s', highlight: true },
    { name: 'Gemini 4 Hydrogen + xf', badge: '3.38× faster · −79% BQ', fromW: 72, toW: 21, label: '190s → 56s' },
    { name: 'Claude Opus 5.5 + xf', badge: '2.89× faster · −69% BQ', fromW: 48, toW: 17, label: '127s → 44s' },
    { name: 'Gemini 4 Neon + xf', badge: '3.10× faster · −85% BQ', fromW: 96, toW: 31, label: '297s → 96s' },
  ];

  return (
    <div style={{ flex: 1, padding: '44px 56px', fontFamily: '"Fragment Mono", monospace', display: 'flex', flexDirection: 'column', justifyContent: 'center', gap: 22 }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'baseline' }}>
        <div style={{ fontFamily: '"Martian Mono", monospace', fontSize: 32, fontWeight: 600, color: C.fg }}>
          Measured on <span style={{ color: C.green }}>four</span> frontier models
        </div>
        <div style={{ fontSize: 18, color: C.dim }}>15 scenarios · ~200 models</div>
      </div>

      <div style={{ display: 'flex', flexDirection: 'column', gap: 18 }}>
        {rows.map((r) => {
          const w = r.fromW + (r.toW - r.fromW) * prog;
          return (
            <div
              key={r.name}
              style={{
                padding: '18px 24px',
                borderRadius: 14,
                backgroundColor: r.highlight ? 'rgba(143, 214, 148, 0.14)' : C.panel,
                border: `1px solid ${r.highlight ? C.green : C.rule}`,
                display: 'flex',
                flexDirection: 'column',
                gap: 10,
              }}
            >
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', fontSize: 22 }}>
                <span style={{ color: C.fg, fontWeight: 700 }}>{r.name}</span>
                <div style={{ display: 'flex', alignItems: 'center', gap: 16 }}>
                  <span style={{ color: C.green, fontWeight: 700 }}>{r.badge}</span>
                  <span style={{ color: C.dim, minWidth: 160, textAlign: 'right' }}>{r.label}</span>
                </div>
              </div>
              <div style={{ height: 14, borderRadius: 99, backgroundColor: '#1d2420', overflow: 'hidden' }}>
                <div
                  style={{
                    height: '100%',
                    width: `${w}%`,
                    borderRadius: 99,
                    backgroundColor: r.highlight ? C.green : '#6ed682',
                  }}
                />
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
};

/**
 * 0:30.08 - 0:34.09 (frames 722..817 @ 24fps, 96 frames = 4.0s):
 * Screen Clears & Blooms xf Logo for Hero Push-In
 */
const LogoBloomScene: React.FC<{ f: number }> = ({ f }) => {
  const s = spring({ frame: f, fps: 24, config: { damping: 14, stiffness: 130 } });
  const glow = interpolate(f, [0, 72], [0.28, 0.78], { extrapolateRight: 'clamp' });
  return (
    <div
      style={{
        flex: 1,
        backgroundColor: '#0b0d0c',
        display: 'flex',
        flexDirection: 'column',
        alignItems: 'center',
        justifyContent: 'center',
        gap: 28,
        backgroundImage: `radial-gradient(45% 55% at 50% 48%, rgba(26, 127, 55, ${glow}), transparent 72%)`,
      }}
    >
      <div
        style={{
          width: 220,
          height: 220,
          borderRadius: 48,
          backgroundColor: C.badge,
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          fontFamily: '"Martian Mono", monospace',
          fontSize: 116,
          fontWeight: 700,
          color: '#ffffff',
          letterSpacing: '-0.05em',
          transform: `scale(${0.75 + 0.25 * s})`,
          boxShadow: '0 0 120px rgba(143, 214, 148, 0.5), inset 0 2px 0 rgba(255,255,255,0.28)',
        }}
      >
        xf
      </div>
      <div style={{ fontFamily: '"Fragment Mono", monospace', fontSize: 30, color: C.green }}>
        xf.dataformtools.com
      </div>
    </div>
  );
};

export const MacBookScreen: React.FC = () => {
  const frame = useCurrentFrame();

  let content: React.ReactNode;
  let appTitle = 'feat/orders-v2';

  if (frame < 241) {
    content = <BackgroundRefactorScreen f={frame} />;
    appTitle = 'feat/orders-v2 · Pull Request #418';
  } else if (frame < 337) {
    content = <CostScene f={frame - 241} />;
    appTitle = 'xf cost — analytics-prod';
  } else if (frame < 434) {
    content = <ImpactPRScene f={frame - 337} />;
    appTitle = 'GitHub · PR #418 · xf check';
  } else if (frame < 530) {
    content = <AgentGrillScene f={frame - 434} />;
    appTitle = 'Agent Session · xf-checks';
  } else if (frame < 626) {
    content = <XfWebScene f={frame - 530} />;
    appTitle = 'xf web — 127.0.0.1';
  } else if (frame < 674) {
    content = <GatePassScene f={frame - 626} />;
    appTitle = 'xf check — passed';
  } else if (frame < 722) {
    content = <BenchmarkScene f={frame - 674} />;
    appTitle = 'xf.dataformtools.com · Benchmarks';
  } else {
    content = <LogoBloomScene f={frame - 722} />;
    appTitle = 'xf';
  }

  return (
    <AbsoluteFill style={{ backgroundColor: C.bg, color: C.fg, display: 'flex', flexDirection: 'column', overflow: 'hidden' }}>
      <style>{fontCss}</style>
      {frame < 722 && <MenuBar app={appTitle} />}
      {content}
    </AbsoluteFill>
  );
};
