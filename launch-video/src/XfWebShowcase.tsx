import React from 'react';
import { interpolate, spring } from 'remotion';

const C = {
  bg: '#0c0e0d',
  panel: '#111513',
  surface: '#161c18',
  rule: '#26302a',
  fg: '#edf3ee',
  dim: '#859188',
  green: '#8fd694',
  badge: '#1a7f37',
  amber: '#e3b341',
  red: '#ff7b72',
  cyan: '#79c0ff',
  purple: '#d2a8ff',
};

const CursorArrow: React.FC<{ x: number; y: number; scale?: number; opacity?: number }> = ({
  x,
  y,
  scale = 1,
  opacity = 1,
}) => (
  <svg
    width="32"
    height="38"
    viewBox="0 0 28 34"
    style={{
      position: 'absolute',
      left: x,
      top: y,
      opacity,
      transform: `scale(${scale})`,
      transformOrigin: 'top left',
      filter: 'drop-shadow(0 5px 10px rgba(0,0,0,0.85))',
      pointerEvents: 'none',
      zIndex: 40,
    }}
  >
    <path
      d="M2 2 L2 28 L8.5 22 L13.5 31 L17.5 29 L12.5 20 L21 20 Z"
      fill="#ffffff"
      stroke="#080a09"
      strokeWidth="2.2"
      strokeLinejoin="round"
    />
  </svg>
);

const LeftRail: React.FC<{ active: number; accent?: string; border?: string; bg?: string }> = ({
  active,
  accent = C.green,
  border = C.rule,
  bg = '#090c0a',
}) => {
  const icons = ['▤', '⌕', '⎇', '◫', '▸_'];
  return (
    <div
      style={{
        width: 52,
        backgroundColor: bg,
        borderRight: `1px solid ${border}`,
        display: 'flex',
        flexDirection: 'column',
        alignItems: 'center',
        padding: '14px 0',
        gap: 16,
        flexShrink: 0,
      }}
    >
      {icons.map((ic, idx) => (
        <div
          key={ic}
          style={{
            width: 34,
            height: 34,
            borderRadius: 8,
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            fontSize: 18,
            color: idx === active ? accent : C.dim,
            backgroundColor: idx === active ? `${accent}1f` : 'transparent',
            borderLeft: idx === active ? `2px solid ${accent}` : '2px solid transparent',
            position: 'relative',
          }}
        >
          {ic}
          {idx === 2 && (
            <span
              style={{
                position: 'absolute',
                top: 1,
                right: 1,
                fontSize: 11,
                fontWeight: 700,
                backgroundColor: accent,
                color: '#08130b',
                borderRadius: 99,
                padding: '0 4px',
                lineHeight: '14px',
              }}
            >
              3
            </span>
          )}
        </div>
      ))}
      <div style={{ flex: 1 }} />
      <div style={{ fontSize: 18, color: C.dim }}>⚙</div>
    </div>
  );
};

const InlinePill: React.FC<{ label: string; accent?: string }> = ({ label, accent = C.green }) => (
  <span
    style={{
      padding: '5px 13px',
      borderRadius: 99,
      backgroundColor: 'rgba(11, 16, 13, 0.92)',
      border: `1.5px solid ${accent}`,
      color: accent,
      fontFamily: '"Martian Mono", monospace',
      fontSize: 13,
      fontWeight: 700,
      letterSpacing: '0.04em',
      whiteSpace: 'nowrap',
      boxShadow: `0 4px 18px ${accent}22`,
    }}
  >
    {label}
  </span>
);

/**
 * Beat 1 (f 0..47, 0:28..0:30, 2.00s):
 * Hover Definitions on ${ref("stg_orders")} + Column Hover Card on order_total
 */
const HoverDefinitionsBeat: React.FC<{ f: number }> = ({ f }) => {
  const refCardPop = spring({ frame: Math.max(0, f - 4), fps: 24, config: { damping: 15, stiffness: 210 } });
  const colPhase = f >= 23;
  const colCardPop = spring({ frame: Math.max(0, f - 24), fps: 24, config: { damping: 15, stiffness: 220 } });

  // Cursor sits dead-on ${ref("stg_orders")} (x=315, y=184), then glides dead-on order_total row (x=1140, y=462)
  const moveT = interpolate(f, [18, 25], [0, 1], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });
  const easeM = moveT * moveT * (3 - 2 * moveT);
  const cursorX = interpolate(easeM, [0, 1], [315, 1140]);
  const cursorY = interpolate(easeM, [0, 1], [184, 462]);

  const cols = [
    { name: 'order_id', type: 'STRING', desc: 'Unique order identifier' },
    { name: 'customer_id', type: 'STRING', desc: 'Foreign key to dim_customers' },
    { name: 'order_date', type: 'DATE', desc: 'Partition column (UTC)' },
    { name: 'order_total', type: 'NUMERIC', desc: 'Net order amount after discounts', hot: true },
    { name: 'discount_code', type: 'STRING', desc: 'Promo code applied at checkout' },
  ];

  return (
    <div style={{ position: 'relative', flex: 1, display: 'flex', flexDirection: 'column', fontFamily: '"Fragment Mono", monospace' }}>
      <div style={{ flex: 1, display: 'flex', minHeight: 0 }}>
        <LeftRail active={0} />

        {/* Left pane: .sqlx source editor with git gutter & ref hover */}
        <div
          style={{
            flex: 1.15,
            backgroundColor: C.bg,
            borderRight: `1px solid ${C.rule}`,
            padding: '18px 24px',
            position: 'relative',
            display: 'flex',
            flexDirection: 'column',
          }}
        >
          <div style={{ fontSize: 16, color: C.dim, marginBottom: 14, display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
            <div style={{ display: 'flex', gap: 14, alignItems: 'center' }}>
              <span style={{ color: C.fg, fontWeight: 700 }}>definitions/marts/fct_orders.sqlx</span>
              <span style={{ color: C.green, fontSize: 14 }}>● saved</span>
            </div>
            <InlinePill label="HOVER DEFINITIONS & COLUMNS" accent={colPhase ? C.green : C.cyan} />
          </div>

          <div style={{ fontSize: 20, lineHeight: 1.62, display: 'flex', flexDirection: 'column', gap: 2 }}>
            <div>
              <span style={{ color: C.dim, marginRight: 18 }}> 7</span>
              <span style={{ color: C.purple }}>SELECT</span>
            </div>
            <div>
              <span style={{ color: C.dim, marginRight: 18 }}> 8</span>
              <span>  o.order_id, o.customer_id, o.order_date,</span>
            </div>
            <div style={{ backgroundColor: colPhase ? 'rgba(143,214,148,0.10)' : 'transparent', borderRadius: 6 }}>
              <span style={{ color: C.green, marginRight: 18 }}>▎9</span>
              <span>
                {'  '}
                <span style={{ color: colPhase ? C.green : C.fg, textDecoration: colPhase ? 'underline' : 'none' }}>
                  o.order_total
                </span>
                , o.discount_code
              </span>
              <span style={{ color: '#58665c', fontSize: 15, marginLeft: 18 }}>You, 2m ago · keep discount_code</span>
            </div>
            <div style={{ backgroundColor: !colPhase ? 'rgba(121,192,255,0.10)' : 'transparent', borderRadius: 6 }}>
              <span style={{ color: C.dim, marginRight: 18 }}>10</span>
              <span>
                <span style={{ color: C.purple }}>FROM</span>{' '}
                <span
                  style={{
                    color: C.cyan,
                    backgroundColor: 'rgba(121,192,255,0.18)',
                    borderBottom: `2px solid ${C.cyan}`,
                    padding: '2px 6px',
                    borderRadius: 5,
                  }}
                >
                  {'${ref("stg_orders")}'}
                </span>{' '}
                <span style={{ color: C.purple }}>AS</span> o
              </span>
            </div>
            <div>
              <span style={{ color: C.green, marginRight: 18 }}>▎11</span>
              <span style={{ color: C.purple }}>WHERE</span> o.order_date &gt;={' '}
              <span style={{ color: C.amber }}>DATE_SUB</span>(CURRENT_DATE(), INTERVAL 30 DAY)
            </div>
          </div>

          {/* Floating Table Hover Definition Card (from source-smart.js / tableCard) */}
          <div
            style={{
              marginTop: 20,
              transform: `translateY(${(1 - refCardPop) * 14}px) scale(${0.96 + 0.04 * refCardPop})`,
              opacity: refCardPop * (colPhase ? 0.86 : 1),
              backgroundColor: '#131916',
              border: `2px solid ${!colPhase ? C.cyan : C.rule}`,
              borderRadius: 14,
              padding: '18px 22px',
              boxShadow: '0 22px 54px rgba(0,0,0,0.75)',
              display: 'flex',
              flexDirection: 'column',
              gap: 12,
            }}
          >
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
                <span style={{ padding: '3px 9px', borderRadius: 5, backgroundColor: 'rgba(121,192,255,0.18)', color: C.cyan, fontSize: 14, fontWeight: 700 }}>
                  TABLE
                </span>
                <span style={{ fontSize: 19, fontWeight: 700, color: C.fg }}>analytics-prod.staging.stg_orders</span>
              </div>
              <span style={{ fontSize: 15, color: C.green, fontWeight: 700 }}>310.20 GiB</span>
            </div>

            <div style={{ fontSize: 16, color: '#c4d0c7' }}>
              Cleaned customer orders with payment status &amp; promo codes.
            </div>

            <div style={{ display: 'flex', gap: 18, fontSize: 15, color: C.dim }}>
              <span>partition: <strong style={{ color: C.fg }}>order_date</strong></span>
              <span>cluster: <strong style={{ color: C.fg }}>customer_id</strong></span>
              <span>updated: <strong style={{ color: C.amber }}>18m ago</strong></span>
            </div>

            <div style={{ borderTop: `1px solid ${C.rule}`, paddingTop: 10, display: 'flex', flexDirection: 'column', gap: 6, fontSize: 16 }}>
              {cols.slice(0, 4).map((c) => (
                <div key={c.name} style={{ display: 'flex', justifyContent: 'space-between', gap: 12 }}>
                  <span style={{ color: C.fg, fontWeight: 600 }}>{c.name}</span>
                  <span style={{ color: C.cyan, fontSize: 15 }}>{c.type}</span>
                </div>
              ))}
            </div>

            <div style={{ borderTop: `1px solid ${C.rule}`, paddingTop: 8, display: 'flex', gap: 16, fontSize: 14, color: C.dim }}>
              <span><strong style={{ color: C.fg }}>f</strong> filter</span>
              <span><strong style={{ color: C.fg }}>gd</strong> go to definition</span>
              <span><strong style={{ color: C.fg }}>u</strong> BigQuery</span>
              <span><strong style={{ color: C.fg }}>y</strong> copy name</span>
            </div>
          </div>
        </div>

        {/* Right pane: xf web Actions + Columns tab with Column Hover Tooltip */}
        <div
          style={{
            flex: 0.85,
            backgroundColor: C.panel,
            padding: '18px 22px',
            display: 'flex',
            flexDirection: 'column',
            gap: 14,
            position: 'relative',
          }}
        >
          {/* Actions box */}
          <div style={{ border: `1.5px solid ${C.green}`, borderRadius: 12, padding: '14px 18px', backgroundColor: '#0e1310' }}>
            <div style={{ fontSize: 14, color: C.green, marginBottom: 6 }}>actions · definitions/marts/fct_orders.sqlx</div>
            <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 17 }}>
              <span style={{ color: C.cyan, fontWeight: 700 }}>▸ TABLE fct_orders</span>
              <span style={{ color: C.green, fontWeight: 700 }}>18.42 GiB · $0.11</span>
            </div>
            <div style={{ fontSize: 15, color: C.dim, marginTop: 4 }}>partition: order_date · updated 2m ago</div>
          </div>

          {/* Pane 2 tabs */}
          <div style={{ display: 'flex', gap: 20, fontSize: 17, borderBottom: `1px solid ${C.rule}`, paddingBottom: 8 }}>
            <span style={{ color: C.dim }}>sql</span>
            <span style={{ color: C.fg, fontWeight: 700, borderBottom: `2px solid ${C.green}`, paddingBottom: 6 }}>columns (5)</span>
            <span style={{ color: C.cyan }}>lineage ↑3 ↓6</span>
          </div>

          {/* Columns table */}
          <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            {cols.map((c) => {
              const hovered = colPhase && c.hot;
              return (
                <div
                  key={c.name}
                  style={{
                    padding: '11px 14px',
                    borderRadius: 10,
                    backgroundColor: hovered ? 'rgba(143,214,148,0.16)' : '#0f1411',
                    border: `1.5px solid ${hovered ? C.green : C.rule}`,
                    display: 'flex',
                    flexDirection: 'column',
                    gap: 4,
                  }}
                >
                  <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 18 }}>
                    <span style={{ color: hovered ? C.green : C.fg, fontWeight: 700 }}>{c.name}</span>
                    <span style={{ color: C.cyan, fontSize: 15 }}>{c.type}</span>
                  </div>
                  <div style={{ fontSize: 15, color: C.dim }}>{c.desc}</div>
                </div>
              );
            })}
          </div>

          {/* Floating Column Hover Detail Card */}
          {colPhase && (
            <div
              style={{
                position: 'absolute',
                left: 22,
                right: 22,
                bottom: 22,
                transform: `translateY(${(1 - colCardPop) * 16}px) scale(${0.96 + 0.04 * colCardPop})`,
                opacity: colCardPop,
                backgroundColor: '#131b16',
                border: `2px solid ${C.green}`,
                borderRadius: 14,
                padding: '16px 20px',
                boxShadow: '0 22px 60px rgba(0,0,0,0.85), 0 0 38px rgba(143,214,148,0.22)',
                display: 'flex',
                flexDirection: 'column',
                gap: 8,
              }}
            >
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <span style={{ fontSize: 20, fontWeight: 700, color: C.green }}>order_total · NUMERIC</span>
                <span style={{ fontSize: 14, padding: '3px 9px', borderRadius: 6, backgroundColor: 'rgba(143,214,148,0.18)', color: C.green }}>
                  column hover
                </span>
              </div>
              <div style={{ fontSize: 16, color: C.fg }}>
                Net order value in USD after promotional discounts.
              </div>
              <div style={{ fontSize: 15, color: C.cyan }}>
                raw_orders.amount → stg_orders.order_total → rpt_revenue
              </div>
            </div>
          )}
        </div>
      </div>

      {/* Bottom status bar */}
      <div style={{ height: 42, backgroundColor: '#090b0a', borderTop: `1px solid ${C.rule}`, display: 'flex', alignItems: 'center', justifyContent: 'space-between', padding: '0 20px', fontSize: 15 }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
          <span style={{ backgroundColor: C.green, color: '#08130b', padding: '3px 9px', borderRadius: 4, fontWeight: 700 }}>DATAFORM</span>
          <span style={{ color: C.fg }}>⎇ feat/orders-v2 · 20 actions · compiled 0.9s</span>
        </div>
        <span style={{ color: C.dim }}>K hover card · gd definition · ⌘↵ preview · M graph</span>
      </div>

      <CursorArrow x={cursorX} y={cursorY} />
    </div>
  );
};

/**
 * Beat 2 (f 0..47, 0:30..0:32, 2.00s):
 * Live BigQuery Preview Panel (⌘↵) with per-column filters, sort & nested STRUCT cell tree!
 */
const PreviewPanelBeat: React.FC<{ f: number }> = ({ f }) => {
  const slideUp = spring({ frame: f, fps: 24, config: { damping: 16, stiffness: 180 } });
  const filterStr = f < 10 ? '' : f < 16 ? 'A' : 'AU';
  const showStruct = f >= 21;
  const structPop = spring({ frame: Math.max(0, f - 21), fps: 24, config: { damping: 15, stiffness: 210 } });

  // Cursor moves from country filter box -> Row 1 nested ARRAY<STRUCT> cell!
  const cursorT = interpolate(f, [13, 22], [0, 1], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });
  const easeC = cursorT * cursorT * (3 - 2 * cursorT);
  const cursorX = interpolate(easeC, [0, 1], [540, 1060]);
  const cursorY = interpolate(easeC, [0, 1], [218, 286]);

  const rows = [
    { id: 'ORD-9482', date: '2026-12-09', country: 'AU', total: '428.50', items: '[{sku: "PRO-ANNUAL", qty: 2}]' },
    { id: 'ORD-9479', date: '2026-12-09', country: 'AU', total: '312.00', items: '[{sku: "TEAM-SEAT", qty: 4}]' },
    { id: 'ORD-9471', date: '2026-12-08', country: 'AU', total: '249.90', items: '[{sku: "PRO-ANNUAL", qty: 1}]' },
    { id: 'ORD-9464', date: '2026-12-08', country: 'AU', total: '184.20', items: '[{sku: "ADDON-BQ", qty: 3}]' },
    { id: 'ORD-9458', date: '2026-12-07', country: 'AU', total: '129.00', items: '[{sku: "STARTER", qty: 1}]' },
    { id: 'ORD-9451', date: '2026-12-07', country: 'AU', total: '96.40', items: '[{sku: "STARTER", qty: 1}]' },
    { id: 'ORD-9445', date: '2026-12-06', country: 'AU', total: '74.00', items: '[{sku: "ADDON-BQ", qty: 1}]' },
  ];

  return (
    <div style={{ position: 'relative', flex: 1, display: 'flex', flexDirection: 'column', fontFamily: '"Fragment Mono", monospace' }}>
      <div style={{ flex: 1, display: 'flex', minHeight: 0 }}>
        <LeftRail active={4} />

        <div style={{ flex: 1, display: 'flex', flexDirection: 'column', backgroundColor: C.bg, minHeight: 0 }}>
          {/* Compact top editor header showing ⌘↵ trigger + clean inline pill */}
          <div style={{ padding: '14px 24px', borderBottom: `1px solid ${C.rule}`, display: 'flex', justifyContent: 'space-between', alignItems: 'center', backgroundColor: '#0e1210' }}>
            <div style={{ fontSize: 18, color: C.fg, display: 'flex', alignItems: 'center', gap: 16 }}>
              <span style={{ color: C.fg, fontWeight: 700 }}>definitions/marts/fct_orders.sqlx</span>
              <span style={{ padding: '4px 12px', borderRadius: 7, backgroundColor: 'rgba(143,214,148,0.18)', border: `1px solid ${C.green}`, color: C.green, fontSize: 15, fontWeight: 700 }}>
                ⌘↵ Run Preview
              </span>
            </div>
            <InlinePill label="LIVE PREVIEW PANEL · ⌘↵" />
          </div>

          {/* Docked Bottom Preview Panel */}
          <div
            style={{
              flex: 1,
              margin: '14px 20px 18px',
              backgroundColor: C.panel,
              border: `2px solid ${C.green}`,
              borderRadius: 14,
              display: 'flex',
              flexDirection: 'column',
              overflow: 'hidden',
              transform: `translateY(${(1 - slideUp) * 28}px)`,
              boxShadow: '0 24px 64px rgba(0,0,0,0.65)',
              position: 'relative',
            }}
          >
            {/* Preview Tab Bar */}
            <div style={{ padding: '12px 20px', backgroundColor: '#0c100e', borderBottom: `1px solid ${C.rule}`, display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <div style={{ display: 'flex', gap: 22, fontSize: 17 }}>
                <span style={{ color: C.dim }}>log</span>
                <span style={{ color: C.dim }}>jobs</span>
                <span style={{ color: C.dim }}>history</span>
                <span style={{ color: C.green, fontWeight: 700, borderBottom: `2px solid ${C.green}`, paddingBottom: 4 }}>
                  preview · fct_orders
                </span>
                <span style={{ color: C.dim }}>terminal</span>
              </div>
              <div style={{ display: 'flex', gap: 14, alignItems: 'center', fontSize: 16 }}>
                <span style={{ color: C.green, fontWeight: 700 }}>✓ {filterStr ? '42 / 500 rows' : '500 rows'} · 18.42 GiB · 0.8s</span>
                <span style={{ padding: '4px 11px', borderRadius: 7, border: `1px solid ${C.rule}`, color: C.fg, fontSize: 15 }}>export CSV</span>
                <span style={{ color: C.cyan, fontSize: 15 }}>job ↗</span>
              </div>
            </div>

            {/* Table Headers + Live Per-Column Filter Row */}
            <div style={{ padding: '14px 20px', display: 'flex', flexDirection: 'column', gap: 10, flex: 1 }}>
              <div style={{ display: 'grid', gridTemplateColumns: '185px 185px 165px 210px 1fr', gap: 14, fontSize: 17, fontWeight: 700, color: C.fg, padding: '0 8px' }}>
                <span>order_id</span>
                <span>order_date</span>
                <span style={{ color: C.amber }}>country</span>
                <span style={{ color: C.green }}>order_total ↓</span>
                <span style={{ color: C.purple }}>items · ARRAY&lt;STRUCT&gt;</span>
              </div>

              {/* Filter Inputs */}
              <div style={{ display: 'grid', gridTemplateColumns: '185px 185px 165px 210px 1fr', gap: 14, padding: '0 8px' }}>
                {['filter…', 'filter…', filterStr || 'filter…', 'filter…', 'filter JSON…'].map((val, idx) => (
                  <div
                    key={idx}
                    style={{
                      padding: '7px 12px',
                      borderRadius: 8,
                      backgroundColor: '#0a0d0b',
                      border: `1.5px solid ${idx === 2 && filterStr ? C.amber : C.rule}`,
                      color: idx === 2 && filterStr ? C.amber : '#5b675e',
                      fontSize: 16,
                      fontWeight: idx === 2 && filterStr ? 700 : 400,
                    }}
                  >
                    {val}
                  </div>
                ))}
              </div>

              {/* Result Rows */}
              <div style={{ display: 'flex', flexDirection: 'column', gap: 8, marginTop: 4 }}>
                {rows.map((r, i) => (
                  <div
                    key={r.id}
                    style={{
                      display: 'grid',
                      gridTemplateColumns: '185px 185px 165px 210px 1fr',
                      gap: 14,
                      padding: '13px 12px',
                      borderRadius: 9,
                      backgroundColor: i === 0 && showStruct ? 'rgba(143,214,148,0.14)' : i % 2 === 0 ? '#131916' : '#0f1411',
                      border: `1px solid ${i === 0 && showStruct ? C.green : '#1d2520'}`,
                      fontSize: 18,
                      alignItems: 'center',
                    }}
                  >
                    <span style={{ color: C.cyan, fontWeight: 700 }}>{r.id}</span>
                    <span style={{ color: C.fg }}>{r.date}</span>
                    <span>
                      <span style={{ padding: '2px 9px', borderRadius: 5, backgroundColor: 'rgba(227,179,65,0.16)', color: C.amber, fontWeight: 700 }}>
                        {r.country}
                      </span>
                    </span>
                    <span style={{ color: C.green, fontWeight: 700 }}>${r.total}</span>
                    <span style={{ color: C.purple, fontSize: 16 }}>{r.items}</span>
                  </div>
                ))}
              </div>
            </div>

            {/* Nested STRUCT Cell Tree Popover anchored right below Row 1's items cell */}
            {showStruct && (
              <div
                style={{
                  position: 'absolute',
                  right: 34,
                  top: 248,
                  width: 520,
                  transform: `translateY(${(1 - structPop) * 14}px) scale(${0.95 + 0.05 * structPop})`,
                  opacity: structPop,
                  backgroundColor: '#131a16',
                  border: `2px solid ${C.purple}`,
                  borderRadius: 14,
                  padding: '16px 20px',
                  boxShadow: '0 26px 68px rgba(0,0,0,0.92), 0 0 36px rgba(210,168,255,0.20)',
                  fontSize: 16,
                  lineHeight: 1.55,
                }}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', marginBottom: 8 }}>
                  <span style={{ color: C.purple, fontWeight: 700 }}>Cell Value · items[0] (STRUCT)</span>
                  <span style={{ color: C.dim }}>ORD-9482</span>
                </div>
                <div style={{ color: C.fg }}>  sku: <span style={{ color: C.cyan }}>"PRO-ANNUAL"</span></div>
                <div style={{ color: C.fg }}>  qty: <span style={{ color: C.green }}>2</span></div>
                <div style={{ color: C.fg }}>  unit_price: <span style={{ color: C.green }}>214.25</span></div>
              </div>
            )}
          </div>
        </div>
      </div>

      <CursorArrow x={cursorX} y={cursorY} />
    </div>
  );
};

/**
 * Beat 3 (f 0..47, 0:32..0:34, 2.00s):
 * Interactive Dependency Graph (M) with dataset-colored DAG + live dry-run Columns drawer!
 */
const DependencyGraphBeat: React.FC<{ f: number }> = ({ f }) => {
  const edgeProg = interpolate(f, [2, 26], [0, 1], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });
  const pulse = 0.55 + 0.45 * Math.sin(f * 0.28);

  type Node = {
    id: string;
    name: string;
    sub: string;
    x: number;
    y: number;
    color: string;
    dashed?: boolean;
    root?: boolean;
  };

  const nodes: Node[] = [
    { id: 'raw_o', name: 'raw_orders', sub: 'declaration · raw', x: 34, y: 120, color: C.amber, dashed: true },
    { id: 'raw_p', name: 'raw_payments', sub: 'declaration · raw', x: 34, y: 310, color: C.amber, dashed: true },
    { id: 'raw_c', name: 'raw_customers', sub: 'declaration · raw', x: 34, y: 500, color: C.amber, dashed: true },

    { id: 'stg_o', name: 'stg_orders', sub: 'table · staging', x: 295, y: 120, color: C.cyan },
    { id: 'stg_p', name: 'stg_payments', sub: 'table · staging', x: 295, y: 310, color: C.cyan },
    { id: 'stg_c', name: 'stg_customers', sub: 'table · staging', x: 295, y: 500, color: C.cyan },

    { id: 'fct_o', name: 'fct_orders', sub: 'table · marts', x: 556, y: 215, color: C.green, root: true },
    { id: 'dim_c', name: 'dim_customers', sub: 'table · marts', x: 556, y: 455, color: C.green },

    { id: 'rpt_r', name: 'rpt_revenue', sub: 'table · reporting', x: 818, y: 120, color: C.purple },
    { id: 'rpt_p', name: 'rpt_promotions', sub: 'table · reporting', x: 818, y: 310, color: C.purple },
  ];

  const byId = Object.fromEntries(nodes.map((n) => [n.id, n]));
  const edges: [string, string, boolean][] = [
    ['raw_o', 'stg_o', true],
    ['raw_p', 'stg_p', true],
    ['raw_c', 'stg_c', false],
    ['stg_o', 'fct_o', true],
    ['stg_p', 'fct_o', true],
    ['stg_o', 'dim_c', false],
    ['stg_c', 'dim_c', false],
    ['fct_o', 'rpt_r', true],
    ['fct_o', 'rpt_p', true],
  ];

  const nw = 204;
  const nh = 74;

  const sideCols = [
    { name: 'order_id', type: 'STRING', desc: 'Primary key' },
    { name: 'customer_id', type: 'STRING', desc: 'Customer ID' },
    { name: 'order_date', type: 'DATE', desc: 'Partition date' },
    { name: 'country', type: 'STRING', desc: 'ISO-2 country' },
    { name: 'order_total', type: 'NUMERIC', desc: 'Net USD total' },
    { name: 'discount_code', type: 'STRING', desc: 'Promo code' },
  ];

  return (
    <div style={{ position: 'relative', flex: 1, display: 'flex', flexDirection: 'column', fontFamily: '"Fragment Mono", monospace', backgroundColor: C.bg }}>
      {/* Top header matching graph-view.js */}
      <div style={{ padding: '14px 24px', borderBottom: `1px solid ${C.rule}`, backgroundColor: '#0e1310', display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 14 }}>
          <span style={{ padding: '4px 10px', borderRadius: 6, backgroundColor: C.badge, color: '#fff', fontWeight: 800, fontSize: 16 }}>XF</span>
          <span style={{ fontSize: 20, fontWeight: 700, color: C.fg }}>Dependency graph</span>
          <span style={{ fontSize: 16, color: C.dim }}>›</span>
          <span style={{ fontSize: 17, color: C.green }}>fct_orders: what it reads and what reads it</span>
          <span style={{ fontSize: 15, color: C.dim }}>10 actions · 4 datasets</span>
        </div>
        <InlinePill label="DEPENDENCY GRAPH · M" />
      </div>

      {/* Main split: Graph SVG Canvas (left) + Dry-Run Columns Drawer (right) */}
      <div style={{ flex: 1, display: 'flex', minHeight: 0 }}>
        {/* Graph Canvas */}
        <div
          style={{
            flex: 1.95,
            position: 'relative',
            backgroundImage: 'radial-gradient(rgba(143,214,148,0.12) 1.2px, transparent 1.2px)',
            backgroundSize: '26px 26px',
            overflow: 'hidden',
          }}
        >
          {/* Dataset color legend */}
          <div style={{ position: 'absolute', top: 18, left: 26, display: 'flex', gap: 16, fontSize: 15 }}>
            {[
              ['raw (dashed)', C.amber],
              ['staging', C.cyan],
              ['marts', C.green],
              ['reporting', C.purple],
            ].map(([lbl, col]) => (
              <span key={lbl} style={{ display: 'flex', alignItems: 'center', gap: 7, color: C.dim }}>
                <span style={{ width: 10, height: 10, borderRadius: 99, backgroundColor: col }} />
                {lbl}
              </span>
            ))}
          </div>

          <svg width="1060" height="720" viewBox="0 0 1060 720" style={{ width: '100%', height: '100%' }}>
            <defs>
              {/* userSpaceOnUse prevents horizontal zero-height paths from being clipped invisible */}
              <filter id="glowG" filterUnits="userSpaceOnUse" x="0" y="0" width="1060" height="720">
                <feGaussianBlur stdDeviation="4" result="b" />
                <feMerge>
                  <feMergeNode in="b" />
                  <feMergeNode in="SourceGraphic" />
                </feMerge>
              </filter>
            </defs>

            {/* Cubic bezier lineage edges */}
            {edges.map(([aId, bId, hot]) => {
              const a = byId[aId];
              const b = byId[bId];
              const x0 = a.x + nw;
              const y0 = a.y + nh / 2;
              const x1 = b.x - 4;
              const y1 = b.y + nh / 2;
              const mx = (x0 + x1) / 2;
              const d = `M ${x0} ${y0} C ${mx} ${y0}, ${mx} ${y1}, ${x1} ${y1}`;
              return (
                <path
                  key={`${aId}-${bId}`}
                  d={d}
                  fill="none"
                  stroke={hot ? C.green : '#49584f'}
                  strokeWidth={hot ? 3.2 : 2.1}
                  strokeOpacity={hot ? 0.90 : 0.72}
                  strokeDasharray={hot ? '300' : 'none'}
                  strokeDashoffset={hot ? (1 - edgeProg) * 300 : 0}
                  filter={hot ? 'url(#glowG)' : undefined}
                />
              );
            })}

            {/* Action cards */}
            {nodes.map((n) => (
              <g key={n.id} transform={`translate(${n.x}, ${n.y})`}>
                {n.root && (
                  <rect
                    x={-6}
                    y={-6}
                    width={nw + 12}
                    height={nh + 12}
                    rx={16}
                    fill="none"
                    stroke={C.green}
                    strokeWidth={2.5}
                    strokeOpacity={0.35 + 0.45 * pulse}
                  />
                )}
                <rect
                  width={nw}
                  height={nh}
                  rx={12}
                  fill={n.root ? '#142419' : '#121714'}
                  stroke={n.color}
                  strokeWidth={n.root ? 2.8 : 1.8}
                  strokeDasharray={n.dashed ? '6 5' : undefined}
                />
                <rect x={0} y={10} width={5} height={nh - 20} rx={2.5} fill={n.color} />
                <text x={18} y={32} fill={C.fg} fontSize={18} fontWeight={700} fontFamily="Fragment Mono, monospace">
                  {n.name}
                </text>
                <text x={18} y={55} fill={C.dim} fontSize={14} fontFamily="Fragment Mono, monospace">
                  {n.sub}
                </text>
                {n.root && (
                  <g transform={`translate(${nw - 62}, 10)`}>
                    <rect width={50} height={22} rx={6} fill={C.badge} />
                    <text x={25} y={15} textAnchor="middle" fill="#fff" fontSize={11} fontWeight={700} fontFamily="Fragment Mono, monospace">
                      ROOT
                    </text>
                  </g>
                )}
              </g>
            ))}
          </svg>
        </div>

        {/* Right Side Columns Drawer (from graph-view.js Schema component) */}
        <div
          style={{
            flex: 0.9,
            borderLeft: `1px solid ${C.rule}`,
            backgroundColor: C.panel,
            padding: '18px 20px',
            display: 'flex',
            flexDirection: 'column',
            gap: 12,
          }}
        >
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
            <span style={{ fontSize: 18, fontWeight: 700, color: C.green }}>fct_orders · columns</span>
            <span style={{ fontSize: 14, color: C.dim }}>dry run</span>
          </div>
          <div style={{ padding: '8px 12px', borderRadius: 8, backgroundColor: '#0a0d0b', border: `1px solid ${C.rule}`, color: C.dim, fontSize: 15 }}>
            / filter columns…
          </div>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            {sideCols.map((c) => (
              <div
                key={c.name}
                style={{
                  padding: '10px 12px',
                  borderRadius: 9,
                  backgroundColor: '#0f1411',
                  border: `1px solid ${C.rule}`,
                }}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 16 }}>
                  <span style={{ color: C.fg, fontWeight: 700 }}>{c.name}</span>
                  <span style={{ color: C.cyan, fontSize: 14 }}>{c.type}</span>
                </div>
                <div style={{ fontSize: 14, color: C.dim, marginTop: 3 }}>{c.desc}</div>
              </div>
            ))}
          </div>
        </div>
      </div>

      {/* Footer keys */}
      <div style={{ height: 42, backgroundColor: '#090b0a', borderTop: `1px solid ${C.rule}`, display: 'flex', alignItems: 'center', justifyContent: 'space-between', padding: '0 22px', fontSize: 15, color: C.dim }}>
        <span><strong style={{ color: C.fg }}>hjkl</strong> move · <strong style={{ color: C.fg }}>space</strong> expand · <strong style={{ color: C.fg }}>H/L</strong> all up/downstream · <strong style={{ color: C.fg }}>W</strong> whole project · <strong style={{ color: C.fg }}>c</strong> columns</span>
        <span style={{ color: C.green }}>Dataform &amp; dbt</span>
      </div>
    </div>
  );
};

/**
 * Beat 4 (f 0..47, 0:34..0:36, 2.00s):
 * Native Mac App (xf.app) · Dependency Inspector (trace one key across upstream tables, defer → prod)
 * + Live Row Result Grid + 20+ Theme Switcher morph (xf Dark → Tokyo Night → Catppuccin Mocha)!
 */
const AppAndThemesBeat: React.FC<{ f: number }> = ({ f }) => {
  const themeIdx = f < 16 ? 0 : f < 32 ? 1 : 2;
  const themes = [
    { name: 'xf Dark', bg: '#0c0e0d', panel: '#111613', rule: '#26302a', accent: '#8fd694', secondary: '#79c0ff' },
    { name: 'Tokyo Night', bg: '#111422', panel: '#181c30', rule: '#2c3454', accent: '#7aa2f7', secondary: '#bb9af7' },
    { name: 'Catppuccin Mocha', bg: '#14121f', panel: '#1c192b', rule: '#332d4a', accent: '#cba6f7', secondary: '#a6e3a1' },
  ];
  const th = themes[themeIdx];

  const rows = [
    { table: 'marts.fct_orders', env: 'dev', scan: '4.2 MiB', res: '✓ 1 row', at: 4 },
    { table: 'staging.stg_orders', env: 'dev', scan: '1.8 MiB', res: '✓ 1 row', at: 9 },
    { table: 'staging.stg_payments', env: '→ prod', scan: '940 KiB', res: '✓ 1 row', at: 14 },
    { table: 'raw.raw_orders', env: '→ prod', scan: '6.1 MiB', res: '✓ 1 row', at: 19 },
  ];

  return (
    <div
      style={{
        position: 'relative',
        flex: 1,
        display: 'flex',
        flexDirection: 'column',
        fontFamily: '"Fragment Mono", monospace',
        backgroundColor: th.bg,
      }}
    >
      <div style={{ flex: 1, display: 'flex', minHeight: 0 }}>
        <LeftRail active={3} accent={th.accent} border={th.rule} bg={th.bg} />

        <div style={{ flex: 1, padding: '20px 28px', display: 'flex', flexDirection: 'column', gap: 16, position: 'relative' }}>
          {/* Dependency Inspector Header + clean inline pill */}
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 14 }}>
              <div
                style={{
                  width: 42,
                  height: 42,
                  borderRadius: 11,
                  backgroundColor: C.badge,
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                  fontFamily: '"Martian Mono", monospace',
                  fontWeight: 800,
                  fontSize: 21,
                  color: '#fff',
                  boxShadow: `0 0 28px ${th.accent}55`,
                }}
              >
                xf
              </div>
              <div>
                <div style={{ fontSize: 23, fontWeight: 700, color: C.fg }}>
                  Dependency Inspector · <span style={{ color: th.accent }}>xf.app</span>
                </div>
                <div style={{ fontSize: 16, color: C.dim }}>Trace one key across every upstream table simultaneously</div>
              </div>
            </div>
            <InlinePill label={`XF.APP · INSPECTOR · ${th.name.toUpperCase()}`} accent={th.accent} />
          </div>

          {/* Global WHERE filter bar */}
          <div
            style={{
              padding: '13px 20px',
              borderRadius: 12,
              backgroundColor: th.panel,
              border: `2px solid ${th.accent}`,
              display: 'flex',
              justifyContent: 'space-between',
              alignItems: 'center',
              fontSize: 19,
            }}
          >
            <div>
              <span style={{ color: th.secondary, fontWeight: 700 }}>WHERE </span>
              <span style={{ color: C.fg }}>order_id = </span>
              <span style={{ color: th.accent, fontWeight: 700 }}>'ORD-9482'</span>
            </div>
            <div style={{ display: 'flex', gap: 14, alignItems: 'center', fontSize: 16 }}>
              <span style={{ color: th.accent }}>✓ apply to all</span>
              <span style={{ padding: '4px 10px', borderRadius: 7, backgroundColor: `${th.secondary}22`, color: th.secondary, fontWeight: 700 }}>
                defer → prod
              </span>
              <span style={{ padding: '6px 14px', borderRadius: 8, backgroundColor: th.accent, color: '#09100b', fontWeight: 800 }}>
                ▶ Run all
              </span>
            </div>
          </div>

          {/* Middle row: 4 upstream trace rows (left) + Theme Switcher palette (right) */}
          <div style={{ display: 'flex', gap: 24, alignItems: 'flex-start' }}>
            <div style={{ flex: 1.5, display: 'flex', flexDirection: 'column', gap: 10 }}>
              {rows.map((r) => {
                const done = f >= r.at;
                return (
                  <div
                    key={r.table}
                    style={{
                      padding: '14px 20px',
                      borderRadius: 12,
                      backgroundColor: th.panel,
                      border: `1.5px solid ${done ? th.accent : th.rule}`,
                      display: 'flex',
                      justifyContent: 'space-between',
                      alignItems: 'center',
                      fontSize: 18,
                    }}
                  >
                    <div style={{ display: 'flex', alignItems: 'center', gap: 14 }}>
                      <span style={{ color: th.accent, fontWeight: 700 }}>☑</span>
                      <span style={{ color: C.fg, fontWeight: 700 }}>{r.table}</span>
                      <span
                        style={{
                          fontSize: 14,
                          padding: '3px 9px',
                          borderRadius: 6,
                          backgroundColor: r.env.includes('prod') ? `${th.secondary}26` : `${th.accent}22`,
                          color: r.env.includes('prod') ? th.secondary : th.accent,
                          fontWeight: 700,
                        }}
                      >
                        {r.env}
                      </span>
                    </div>
                    <div style={{ display: 'flex', gap: 20, alignItems: 'center' }}>
                      <span style={{ color: C.dim, fontSize: 16 }}>{r.scan}</span>
                      <span style={{ color: done ? th.accent : C.dim, fontWeight: 700, minWidth: 96, textAlign: 'right' }}>
                        {done ? r.res : 'running…'}
                      </span>
                    </div>
                  </div>
                );
              })}
            </div>

            {/* ⌘P Live Theme Switcher Card */}
            <div
              style={{
                flex: 0.72,
                backgroundColor: th.panel,
                border: `2px solid ${th.accent}`,
                borderRadius: 14,
                padding: '16px 18px',
                boxShadow: '0 22px 60px rgba(0,0,0,0.65)',
                display: 'flex',
                flexDirection: 'column',
                gap: 10,
              }}
            >
              <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 16, borderBottom: `1px solid ${th.rule}`, paddingBottom: 9 }}>
                <span style={{ color: C.fg, fontWeight: 700 }}>&gt; View: colour theme</span>
                <span style={{ color: th.accent, fontSize: 14 }}>20+ themes</span>
              </div>
              {themes.map((item, idx) => (
                <div
                  key={item.name}
                  style={{
                    padding: '10px 14px',
                    borderRadius: 9,
                    backgroundColor: idx === themeIdx ? `${item.accent}24` : 'transparent',
                    border: `1px solid ${idx === themeIdx ? item.accent : 'transparent'}`,
                    display: 'flex',
                    justifyContent: 'space-between',
                    alignItems: 'center',
                    fontSize: 17,
                  }}
                >
                  <span style={{ color: idx === themeIdx ? item.accent : C.dim, fontWeight: idx === themeIdx ? 700 : 400 }}>
                    {idx === themeIdx ? '▸ ' : '  '}
                    {item.name}
                  </span>
                  <div style={{ display: 'flex', gap: 6 }}>
                    <span style={{ width: 12, height: 12, borderRadius: 99, backgroundColor: item.accent }} />
                    <span style={{ width: 12, height: 12, borderRadius: 99, backgroundColor: item.secondary }} />
                  </div>
                </div>
              ))}
            </div>
          </div>

          {/* Inspector Matched Row Result Preview Card */}
          <div
            style={{
              padding: '16px 20px',
              borderRadius: 12,
              backgroundColor: th.panel,
              border: `1.5px solid ${th.rule}`,
              display: 'flex',
              flexDirection: 'column',
              gap: 10,
            }}
          >
            <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 15 }}>
              <span style={{ color: th.accent, fontWeight: 700 }}>Result · marts.fct_orders (1 row matched across 4 upstream tables)</span>
              <span style={{ color: C.dim }}>SELECT * FROM `analytics-prod.marts.fct_orders` WHERE order_id = 'ORD-9482'</span>
            </div>
            <div style={{ display: 'grid', gridTemplateColumns: '170px 170px 160px 120px 170px 1fr', gap: 14, fontSize: 16, color: C.dim, borderBottom: `1px solid ${th.rule}`, paddingBottom: 6 }}>
              <span>order_id</span>
              <span>customer_id</span>
              <span>order_date</span>
              <span>country</span>
              <span>order_total</span>
              <span>discount_code</span>
            </div>
            <div style={{ display: 'grid', gridTemplateColumns: '170px 170px 160px 120px 170px 1fr', gap: 14, fontSize: 18, fontWeight: 600 }}>
              <span style={{ color: th.secondary }}>ORD-9482</span>
              <span style={{ color: C.fg }}>CUS-4410</span>
              <span style={{ color: C.fg }}>2026-12-09</span>
              <span style={{ color: C.amber }}>AU</span>
              <span style={{ color: th.accent }}>$428.50</span>
              <span style={{ color: C.fg }}>SUMMER20</span>
            </div>
          </div>

          {/* Bottom Capability Strip */}
          <div style={{ marginTop: 'auto', display: 'flex', gap: 12, flexWrap: 'wrap' }}>
            {[
              'Native Mac App (xf.app)',
              'Scratch SQL Tabs',
              'Inline Git Blame & Diffs',
              'Defer to Prod',
              'Vim & VS Code Keys',
            ].map((chip) => (
              <span
                key={chip}
                style={{
                  padding: '8px 15px',
                  borderRadius: 9,
                  backgroundColor: th.panel,
                  border: `1px solid ${th.rule}`,
                  color: C.fg,
                  fontSize: 16,
                  fontWeight: 600,
                }}
              >
                <span style={{ color: th.accent }}>✓ </span>
                {chip}
              </span>
            ))}
          </div>
        </div>
      </div>
    </div>
  );
};

/**
 * 8.00-second (192 frames @ 24fps) marketing showcase of xf web & xf app:
 *   f   0..47  (2.0s): Hover Definitions & Column Hover
 *   f  48..95  (2.0s): Live BigQuery Preview Panel (⌘↵)
 *   f  96..143 (2.0s): Interactive Dependency Graph (M) + Dry-Run Columns
 *   f 144..191 (2.0s): Native xf.app · Dependency Inspector & 20+ Live Themes
 */
export const XfWebShowcase: React.FC<{ f: number }> = ({ f }) => {
  if (f < 48) {
    return <HoverDefinitionsBeat f={f} />;
  }
  if (f < 96) {
    return <PreviewPanelBeat f={f - 48} />;
  }
  if (f < 144) {
    return <DependencyGraphBeat f={f - 96} />;
  }
  return <AppAndThemesBeat f={f - 144} />;
};
