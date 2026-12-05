import React from 'react';
import { AbsoluteFill, interpolate, spring, staticFile, useCurrentFrame, useVideoConfig } from 'remotion';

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
  fg: '#e8eee9',
  dim: '#7f8a82',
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
      height: 44,
      backgroundColor: '#090b0a',
      borderBottom: `1px solid ${C.rule}`,
      display: 'flex',
      alignItems: 'center',
      justifyContent: 'space-between',
      padding: '0 24px',
      fontFamily: '"Fragment Mono", monospace',
      fontSize: 16,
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
 * 0:00 - 0:10 (frames 0..299): Chaotic 4-pane agent terminal refactor on feat/orders-v2
 */
const ChaosPanes: React.FC<{ f: number }> = ({ f }) => {
  const pulse = Math.sin(f * 0.25) > 0 ? 1 : 0.35;
  const scroll1 = Math.min(f * 1.4, 240);
  const bqCount = Math.min(31, 4 + Math.floor(f / 9));
  const mib = (28 + f * 0.62).toFixed(1);

  const paneStyle: React.CSSProperties = {
    backgroundColor: '#0e1110',
    border: `1px solid ${C.rule}`,
    borderRadius: 12,
    padding: '18px 22px',
    overflow: 'hidden',
    display: 'flex',
    flexDirection: 'column',
    gap: 10,
    fontFamily: '"Fragment Mono", monospace',
    fontSize: 18,
    lineHeight: 1.5,
  };

  return (
    <div style={{ flex: 1, display: 'grid', gridTemplateColumns: '1fr 1fr', gridTemplateRows: '1fr 1fr', gap: 16, padding: 20 }}>
      {/* Pane 1: Claude Code dropping discount_code */}
      <div style={paneStyle}>
        <div style={{ color: C.amber, fontSize: 16 }}>● Claude Code · definitions/marts/fct_orders.sqlx</div>
        <div>
          <div style={{ color: C.dim }}>Refactoring mart schema for orders v2...</div>
          <div style={{ color: C.red, backgroundColor: 'rgba(255,123,114,0.12)', padding: '2px 8px', marginTop: 6 }}>
            -  o.discount_code,
          </div>
          <div style={{ color: C.red, backgroundColor: 'rgba(255,123,114,0.12)', padding: '2px 8px' }}>
            -  CAST(o.order_total AS FLOAT64) AS order_total
          </div>
          <div style={{ color: C.green, backgroundColor: 'rgba(143,214,148,0.10)', padding: '2px 8px' }}>
            +  CAST(o.order_total AS NUMERIC) AS order_total
          </div>
          <div style={{ color: C.dim, marginTop: 8 }}>✓ Edited definitions/marts/fct_orders.sqlx</div>
          <div style={{ color: C.amber, marginTop: 6 }}>
            Thinking... ({Math.min(190, Math.floor(f * 0.62))}s · searching downstream refs)
          </div>
        </div>
      </div>

      {/* Pane 2: Codex creating unfiltered fct_order_items */}
      <div style={paneStyle}>
        <div style={{ color: C.cyan, fontSize: 16 }}>● Codex · definitions/marts/fct_order_items.sqlx</div>
        <div>
          <div style={{ color: C.dim }}>Creating new fact table from raw order_lines...</div>
          <div style={{ color: C.fg, marginTop: 6 }}>SELECT order_id, product_id, quantity * unit_price</div>
          <div style={{ color: C.amber, backgroundColor: 'rgba(227,179,65,0.12)', padding: '2px 8px' }}>
            FROM ${'{'}ref(&quot;staging&quot;, &quot;order_lines&quot;){'}'}  -- 9.87B rows (1.39 TiB)
          </div>
          <div style={{ color: C.dim, marginTop: 4 }}>-- no WHERE order_date filter added</div>
          <div style={{ color: C.green, marginTop: 8 }}>✓ Wrote definitions/marts/fct_order_items.sqlx</div>
        </div>
      </div>

      {/* Pane 3: Open PR ready to merge blind */}
      <div style={paneStyle}>
        <div style={{ color: C.purple, fontSize: 16 }}>● GitHub · Pull Request #418</div>
        <div style={{ color: C.fg, fontWeight: 600, fontSize: 21 }}>feat/orders-v2 → main</div>
        <div style={{ color: C.dim }}>4 files changed · +142 −38 · dataform compile passed</div>
        <div style={{ display: 'flex', gap: 12, marginTop: 12, alignItems: 'center' }}>
          <div
            style={{
              backgroundColor: '#238636',
              color: '#fff',
              padding: '8px 18px',
              borderRadius: 8,
              fontSize: 17,
              fontWeight: 600,
              opacity: 0.7 + 0.3 * pulse,
            }}
          >
            Merge pull request
          </div>
          <span style={{ color: C.red, fontSize: 16 }}>No cost or lineage gate configured</span>
        </div>
      </div>

      {/* Pane 4: Agent burning BigQuery INFORMATION_SCHEMA queries */}
      <div style={paneStyle}>
        <div style={{ color: C.red, fontSize: 16 }}>● bq query · Control agent hunting manually</div>
        <div style={{ color: C.dim }}>Tool call #{bqCount} · scanning INFORMATION_SCHEMA.JOBS...</div>
        <div style={{ color: C.fg }}>SELECT referenced_tables FROM `region-us`.INFORMATION_SCHEMA</div>
        <div style={{ color: C.amber, marginTop: 8 }}>
          Bytes billed so far: <span style={{ fontWeight: 700 }}>{mib} MiB</span>
        </div>
        <div style={{ color: C.dim }}>Checking views in analytics-prod... still running...</div>
      </div>
    </div>
  );
};

/**
 * 0:10 - 0:14 (frames 300..419): xf cost --fail-over 1TB
 */
const CostScene: React.FC<{ f: number }> = ({ f }) => {
  const rows = [
    {
      mark: '⚠', col: C.amber, name: 'fct_order_items',
      main: '—', branch: '1.42 TiB   $8.87', delta: 'new',
      warn: '[MISSING PARTITION FILTER: order_date]',
      highlight: true,
    },
    { mark: '✓', col: C.green, name: 'fct_orders', main: '310.20 GiB', branch: '214.08 GiB   $1.31', delta: '-96.12 GiB', warn: '' },
    { mark: '✓', col: C.green, name: 'agg_daily_revenue', main: ' 25.75 GiB', branch: ' 38.50 GiB   $0.24', delta: '+12.75 GiB', warn: '' },
    { mark: '✓', col: C.green, name: 'dim_customers', main: '  4.67 GiB', branch: '  4.67 GiB   $0.03', delta: '      0 B', warn: '' },
  ];

  const cmdChars = Math.min(26, Math.floor(f * 2.2));
  const cmd = 'xf cost --fail-over 1TB'.slice(0, cmdChars);
  const gateShow = f > 46;
  const gatePulse = 0.82 + 0.18 * Math.sin((f - 46) * 0.35);

  return (
    <div style={{ flex: 1, padding: '44px 56px', fontFamily: '"Fragment Mono", monospace', display: 'flex', flexDirection: 'column', gap: 18 }}>
      <div style={{ fontSize: 34, color: C.fg, display: 'flex', alignItems: 'center', gap: 16 }}>
        <span style={{ color: C.green }}>$</span>
        <span>{cmd}</span>
        {f < 16 && <span style={{ width: 16, height: 34, backgroundColor: C.green, display: 'inline-block' }} />}
      </div>

      {f >= 12 && (
        <div style={{ fontSize: 21, color: C.dim, lineHeight: 1.5 }}>
          <span style={{ color: C.fg, fontWeight: 700 }}>4 changed actions</span> in feat/orders-v2 vs origin/main @ 4e1c9a2 ·{' '}
          <span style={{ color: C.green }}>$0 dry run in analytics-prod (US)</span>
        </div>
      )}

      {/* Ledger Table */}
      <div style={{ marginTop: 12, display: 'flex', flexDirection: 'column', gap: 14 }}>
        {f >= 16 && (
          <div style={{ display: 'grid', gridTemplateColumns: '42px 300px 180px 290px 190px 1fr', fontSize: 18, color: C.dim, paddingBottom: 8, borderBottom: `1px solid ${C.rule}` }}>
            <span />
            <span>marts.</span>
            <span>origin/main</span>
            <span>feat/orders-v2</span>
            <span>change</span>
            <span />
          </div>
        )}

        {rows.map((r, i) => {
          const appear = 20 + i * 6;
          if (f < appear) return null;
          const op = interpolate(f, [appear, appear + 5], [0, 1], { extrapolateRight: 'clamp' });
          return (
            <div
              key={r.name}
              style={{
                opacity: op,
                display: 'grid',
                gridTemplateColumns: '42px 300px 180px 290px 190px 1fr',
                alignItems: 'center',
                fontSize: 22,
                padding: r.highlight ? '14px 14px' : '6px 14px',
                marginLeft: -14,
                marginRight: -14,
                borderRadius: 10,
                backgroundColor: r.highlight ? 'rgba(227, 179, 65, 0.12)' : 'transparent',
                border: r.highlight ? '1px solid rgba(227, 179, 65, 0.35)' : '1px solid transparent',
              }}
            >
              <span style={{ color: r.col, fontWeight: 700 }}>{r.mark}</span>
              <span style={{ color: C.fg, fontWeight: r.highlight ? 700 : 400 }}>{r.name}</span>
              <span style={{ color: C.dim }}>{r.main}</span>
              <span style={{ color: r.highlight ? C.amber : C.fg, fontWeight: r.highlight ? 700 : 400 }}>{r.branch}</span>
              <span style={{ color: r.delta === 'new' ? C.cyan : r.delta.startsWith('-') ? C.green : C.dim }}>{r.delta}</span>
              <span style={{ color: C.amber, fontSize: 17, fontWeight: 600 }}>{r.warn}</span>
            </div>
          );
        })}

        {f >= 42 && (
          <div style={{ display: 'grid', gridTemplateColumns: '42px 300px 180px 290px 190px 1fr', fontSize: 25, fontWeight: 700, paddingTop: 14, borderTop: `1px solid ${C.rule}` }}>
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
            backgroundColor: 'rgba(255, 123, 114, 0.14)',
            border: '2px solid rgba(255, 123, 114, 0.65)',
            color: C.red,
            fontSize: 28,
            fontWeight: 700,
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            opacity: gatePulse,
          }}
        >
          <span>✗ Gate failed: 1.67 TiB exceeds the limit of 1.00 TiB</span>
          <span style={{ fontSize: 20, padding: '6px 14px', borderRadius: 8, backgroundColor: 'rgba(255,123,114,0.22)' }}>exit 1</span>
        </div>
      )}
    </div>
  );
};

/**
 * 0:14 - 0:18 (frames 420..539): xf check --comment PR Report & Inline Notes
 */
const ImpactPRScene: React.FC<{ f: number }> = ({ f }) => {
  const noteSlide = interpolate(f, [32, 48], [40, 0], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });
  const noteOp = interpolate(f, [32, 46], [0, 1], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });

  return (
    <div style={{ flex: 1, padding: '36px 52px', fontFamily: '"Fragment Mono", monospace', display: 'flex', flexDirection: 'column', gap: 20 }}>
      {/* PR Banner */}
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 16 }}>
          <span style={{ width: 42, height: 42, borderRadius: 10, backgroundColor: C.badge, color: '#fff', display: 'flex', alignItems: 'center', justifyContent: 'center', fontWeight: 700, fontSize: 22 }}>
            xf
          </span>
          <div>
            <div style={{ fontSize: 26, color: C.fg, fontWeight: 700 }}>xf check · Pull Request #418</div>
            <div style={{ fontSize: 17, color: C.dim }}>feat/orders-v2 → main · Dataplex column lineage + dry-run verification</div>
          </div>
        </div>
        <div style={{ padding: '10px 20px', borderRadius: 99, backgroundColor: 'rgba(255,123,114,0.16)', border: '1px solid rgba(255,123,114,0.55)', color: C.red, fontSize: 20, fontWeight: 700 }}>
          ✗ Blocked · 1 Critical
        </div>
      </div>

      {/* Impact Table Card */}
      <div style={{ backgroundColor: C.panel, border: `1px solid ${C.rule}`, borderRadius: 14, overflow: 'hidden' }}>
        <div style={{ padding: '14px 24px', borderBottom: `1px solid ${C.rule}`, backgroundColor: C.surface, display: 'grid', gridTemplateColumns: '64px 240px 380px 1fr', fontSize: 17, color: C.dim }}>
          <span>Mark</span>
          <span>Model</span>
          <span>Schema Change</span>
          <span>Who Breaks (Downstream Readers)</span>
        </div>

        {/* Critical Row */}
        <div style={{ padding: '20px 24px', borderBottom: `1px solid ${C.rule}`, backgroundColor: 'rgba(255,123,114,0.08)', display: 'grid', gridTemplateColumns: '64px 240px 380px 1fr', alignItems: 'start', fontSize: 21, lineHeight: 1.5 }}>
          <span style={{ fontSize: 28 }}>🚨</span>
          <span style={{ color: C.fg, fontWeight: 700 }}>fct_orders</span>
          <span style={{ color: C.red }}>
            drops <b>discount_code</b>
            <br />
            <span style={{ color: C.amber, fontSize: 18 }}>retypes order_total</span>
          </span>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            <div style={{ color: C.fg }}>
              <b style={{ color: C.red }}>finance.revenue_dashboard</b>{' '}
              <span style={{ fontSize: 16, padding: '2px 8px', borderRadius: 6, backgroundColor: 'rgba(255,123,114,0.2)', color: C.red }}>outside project</span>
            </div>
            <div style={{ color: C.fg }}>
              <b style={{ color: C.red }}>rpt_promotions</b>{' '}
              <span style={{ fontSize: 16, color: C.dim }}>· dry run fails (Unrecognized name)</span>
            </div>
          </div>
        </div>

        {/* Warning Row */}
        {f >= 18 && (
          <div style={{ padding: '18px 24px', display: 'grid', gridTemplateColumns: '64px 240px 380px 1fr', alignItems: 'center', fontSize: 20 }}>
            <span style={{ fontSize: 26 }}>⚠️</span>
            <span style={{ color: C.fg, fontWeight: 600 }}>dim_customers</span>
            <span style={{ color: C.amber }}>customer_since: TIMESTAMP → DATE</span>
            <span style={{ color: C.dim }}>rpt_cohorts · derived · not changed here</span>
          </div>
        )}
      </div>

      {/* Inline PR Line Annotations */}
      <div style={{ opacity: noteOp, transform: `translateY(${noteSlide}px)`, display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 18, marginTop: 'auto' }}>
        <div style={{ padding: '20px 24px', borderRadius: 12, backgroundColor: 'rgba(255,123,114,0.11)', borderLeft: `5px solid ${C.red}`, border: `1px solid rgba(255,123,114,0.35)` }}>
          <div style={{ fontSize: 19, color: C.red, fontWeight: 700 }}>Dropped column still read</div>
          <div style={{ fontSize: 16, color: C.cyan, marginTop: 4 }}>definitions/marts/fct_orders.sqlx:41</div>
          <div style={{ fontSize: 17, color: C.fg, marginTop: 8 }}>discount_code is read by finance.revenue_dashboard &amp; rpt_promotions.</div>
        </div>
        <div style={{ padding: '20px 24px', borderRadius: 12, backgroundColor: 'rgba(227,179,65,0.10)', borderLeft: `5px solid ${C.amber}`, border: `1px solid rgba(227,179,65,0.35)` }}>
          <div style={{ fontSize: 19, color: C.amber, fontWeight: 700 }}>No partition filter</div>
          <div style={{ fontSize: 16, color: C.cyan, marginTop: 4 }}>definitions/marts/fct_order_items.sqlx:19</div>
          <div style={{ fontSize: 17, color: C.fg, marginTop: 8 }}>Reads staging.order_lines without filtering on order_date (1.42 TiB).</div>
        </div>
      </div>
    </div>
  );
};

/**
 * 0:18 - 0:22 (frames 540..659): Agent JSON + Human Grill (xf-checks skill)
 */
const AgentGrillScene: React.FC<{ f: number }> = ({ f }) => {
  const picked = f >= 76;
  const grillOp = interpolate(f, [26, 40], [0, 1], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });

  return (
    <div style={{ flex: 1, padding: '40px 56px', fontFamily: '"Fragment Mono", monospace', display: 'flex', flexDirection: 'column', gap: 22 }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <div style={{ fontSize: 28, color: C.fg }}>
          <span style={{ color: C.green }}>$</span> xf impact --json
        </div>
        <span style={{ fontSize: 18, padding: '6px 14px', borderRadius: 8, backgroundColor: C.surface, border: `1px solid ${C.rule}`, color: C.green }}>
          xf-checks Agent Skill
        </span>
      </div>

      {/* Crisp JSON Card */}
      <div style={{ padding: '22px 28px', borderRadius: 14, backgroundColor: C.panel, border: `1px solid ${C.rule}`, fontSize: 21, lineHeight: 1.55 }}>
        <div>
          {'{ '}
          <span style={{ color: C.cyan }}>&quot;worst&quot;</span>: <span style={{ color: C.red, fontWeight: 700 }}>&quot;critical&quot;</span>,{' '}
          <span style={{ color: C.cyan }}>&quot;atRisk&quot;</span>: [{'{'}
        </div>
        <div style={{ paddingLeft: 28 }}>
          <span style={{ color: C.cyan }}>&quot;table&quot;</span>: <span style={{ color: C.fg }}>&quot;analytics-prod.marts.fct_orders&quot;</span>,
        </div>
        <div style={{ paddingLeft: 28 }}>
          <span style={{ color: C.cyan }}>&quot;column&quot;</span>: <span style={{ color: C.amber }}>&quot;discount_code&quot;</span>,{' '}
          <span style={{ color: C.cyan }}>&quot;change&quot;</span>: <span style={{ color: C.red }}>&quot;dropped&quot;</span>,
        </div>
        <div style={{ paddingLeft: 28 }}>
          <span style={{ color: C.cyan }}>&quot;readers&quot;</span>: [<span style={{ color: C.fg }}>&quot;finance.revenue_dashboard&quot;</span>, <span style={{ color: C.fg }}>&quot;rpt_promotions&quot;</span>]
        </div>
        <div>{'}]}] }'}</div>
      </div>

      {/* Human-in-the-loop Grill Prompt */}
      <div style={{ opacity: grillOp, padding: '26px 30px', borderRadius: 16, backgroundColor: '#121814', border: `2px solid ${picked ? C.green : C.amber}`, display: 'flex', flexDirection: 'column', gap: 14, marginTop: 'auto' }}>
        <div style={{ fontSize: 24, color: C.fg, fontWeight: 700 }}>
          <span style={{ color: C.amber, marginRight: 12 }}>?</span>
          fct_orders drops <span style={{ color: C.red }}>discount_code</span>, and 2 readers still use it:
        </div>

        <div
          style={{
            padding: '14px 20px',
            borderRadius: 10,
            backgroundColor: picked ? 'rgba(143, 214, 148, 0.20)' : 'rgba(143, 214, 148, 0.09)',
            border: `1px solid ${picked ? C.green : 'rgba(143,214,148,0.35)'}`,
            fontSize: 22,
            color: C.green,
            fontWeight: 700,
            display: 'flex',
            justifyContent: 'space-between',
          }}
        >
          <span>▸ [a] Keep discount_code &amp; update rpt_promotions (recommended)</span>
          {picked && <span>✓ Selected</span>}
        </div>
        <div style={{ padding: '8px 20px', fontSize: 20, color: C.dim }}>  [b] Keep discount_code until finance migrates</div>
        <div style={{ padding: '8px 20px', fontSize: 20, color: C.dim }}>  [c] Merge, and notify dashboard owners</div>
      </div>
    </div>
  );
};

/**
 * 0:22 - 0:26 (frames 660..779): xf web (xf Dark) live edit + dry-run byte drop!
 */
const XfWebScene: React.FC<{ f: number }> = ({ f }) => {
  const filterLine = 'WHERE order_date >= DATE_SUB(CURRENT_DATE(), INTERVAL 30 DAY)';
  const typed = Math.min(filterLine.length, Math.max(0, Math.floor((f - 10) * 1.45)));
  const fixed = f >= 62;
  const gib = fixed
    ? interpolate(f, [62, 82], [1420, 18.42], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' })
    : 1420;
  const usd = fixed
    ? interpolate(f, [62, 82], [8.87, 0.11], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' })
    : 8.87;
  const costLabel = gib > 500 ? `${(gib / 1024).toFixed(2)} TiB` : `${gib.toFixed(2)} GiB`;

  return (
    <div style={{ flex: 1, display: 'flex', flexDirection: 'column', padding: 18, gap: 14, fontFamily: '"Fragment Mono", monospace' }}>
      <div style={{ flex: 1, display: 'grid', gridTemplateColumns: '1.05fr 1fr', gap: 16 }}>
        {/* Left: SQLX Source Editor */}
        <div style={{ backgroundColor: C.bg, border: `1px solid ${C.rule}`, borderRadius: 12, padding: '20px 24px', display: 'flex', flexDirection: 'column', gap: 8, fontSize: 20, lineHeight: 1.55 }}>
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
          {/* Live added partition filter line */}
          <div
            style={{
              marginTop: 6,
              padding: '8px 12px',
              borderRadius: 8,
              backgroundColor: 'rgba(143, 214, 148, 0.14)',
              borderLeft: `4px solid ${C.green}`,
              color: C.green,
              fontSize: 19,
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
            boxShadow: fixed ? '0 0 40px rgba(143,214,148,0.14)' : '0 0 36px rgba(227,179,65,0.12)',
          }}
        >
          <div style={{ fontSize: 17, color: fixed ? C.green : C.amber, fontWeight: 700 }}>
            actions · definitions/marts/fct_order_items.sqlx
          </div>

          <div style={{ padding: '18px 20px', borderRadius: 10, backgroundColor: C.surface, border: `1px solid ${C.rule}`, display: 'flex', flexDirection: 'column', gap: 10 }}>
            <div style={{ fontSize: 20, color: C.fg, fontWeight: 700 }}>
              <span style={{ color: C.cyan, marginRight: 10 }}>▸ TABLE</span>
              analytics-prod.marts.fct_order_items
            </div>
            <div style={{ display: 'flex', alignItems: 'baseline', gap: 16, marginTop: 6 }}>
              <span style={{ fontSize: 18, color: C.dim }}>dry run</span>
              <span style={{ fontSize: 38, fontWeight: 700, color: fixed ? C.green : C.amber }}>
                {costLabel}
              </span>
              <span style={{ fontSize: 26, color: fixed ? C.green : C.dim }}>
                ${usd.toFixed(2)}
              </span>
            </div>
            <div style={{ fontSize: 18, color: fixed ? C.green : C.amber, fontWeight: 600 }}>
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

      {/* xf web Signature Bottom Status Bar */}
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
 * 0:26 - 0:28 (frames 780..839): Gate Flips Green (exit 0)
 */
const GatePassScene: React.FC<{ f: number }> = ({ f }) => {
  const pop = spring({ frame: f, fps: 30, config: { damping: 14, stiffness: 180 } });
  return (
    <div style={{ flex: 1, padding: '64px 80px', fontFamily: '"Fragment Mono", monospace', display: 'flex', flexDirection: 'column', justifyContent: 'center', gap: 26 }}>
      <div style={{ fontSize: 32, color: C.fg }}>
        <span style={{ color: C.green }}>$</span> xf check --fail-on critical --fail-over 1TB
      </div>

      <div
        style={{
          transform: `scale(${0.92 + 0.08 * pop})`,
          padding: '36px 40px',
          borderRadius: 18,
          backgroundColor: 'rgba(143, 214, 148, 0.12)',
          border: `2px solid ${C.green}`,
          display: 'flex',
          flexDirection: 'column',
          gap: 18,
          boxShadow: '0 0 80px rgba(143, 214, 148, 0.18)',
        }}
      >
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
          <span style={{ fontSize: 42, fontWeight: 700, color: C.green }}>✓ All pre-merge gates passed</span>
          <span style={{ fontSize: 24, padding: '8px 18px', borderRadius: 10, backgroundColor: C.badge, color: '#fff', fontWeight: 700 }}>exit 0</span>
        </div>
        <div style={{ fontSize: 24, color: C.fg }}>✓ xf cost · 275.67 GiB · $1.68 (−64.95 GiB vs main · $0 dry run)</div>
        <div style={{ fontSize: 24, color: C.fg }}>✓ xf impact · 0 critical · all downstream readers verified</div>
      </div>
    </div>
  );
};

/**
 * 0:28 - 0:30 (frames 840..899): Animated Benchmark Receipt
 */
const BenchmarkScene: React.FC<{ f: number }> = ({ f }) => {
  const prog = interpolate(f, [4, 34], [0, 1], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });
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
                backgroundColor: r.highlight ? 'rgba(143, 214, 148, 0.12)' : C.panel,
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
 * 0:30 - 0:34 (frames 900..1019): Screen Clears & Blooms xf Logo for Camera Push-In
 */
const LogoBloomScene: React.FC<{ f: number }> = ({ f }) => {
  const s = spring({ frame: f, fps: 30, config: { damping: 14, stiffness: 120 } });
  const glow = interpolate(f, [0, 90], [0.25, 0.7], { extrapolateRight: 'clamp' });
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
          width: 210,
          height: 210,
          borderRadius: 46,
          backgroundColor: C.badge,
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          fontFamily: '"Martian Mono", monospace',
          fontSize: 112,
          fontWeight: 700,
          color: '#ffffff',
          letterSpacing: '-0.05em',
          transform: `scale(${0.75 + 0.25 * s})`,
          boxShadow: '0 0 110px rgba(143, 214, 148, 0.45), inset 0 2px 0 rgba(255,255,255,0.28)',
        }}
      >
        xf
      </div>
      <div style={{ fontFamily: '"Fragment Mono", monospace', fontSize: 28, color: C.green }}>
        xf.dataformtools.com
      </div>
    </div>
  );
};

export const MacBookScreen: React.FC = () => {
  const frame = useCurrentFrame();

  let content: React.ReactNode;
  let appTitle = 'Ghostty — feat/orders-v2';

  if (frame < 300) {
    content = <ChaosPanes f={frame} />;
    appTitle = 'Ghostty — 4 agent panes · feat/orders-v2';
  } else if (frame < 420) {
    content = <CostScene f={frame - 300} />;
    appTitle = 'xf cost — analytics-prod';
  } else if (frame < 540) {
    content = <ImpactPRScene f={frame - 420} />;
    appTitle = 'GitHub · PR #418 · xf check';
  } else if (frame < 660) {
    content = <AgentGrillScene f={frame - 540} />;
    appTitle = 'Agent Session · xf-checks';
  } else if (frame < 780) {
    content = <XfWebScene f={frame - 660} />;
    appTitle = 'xf web — 127.0.0.1';
  } else if (frame < 840) {
    content = <GatePassScene f={frame - 780} />;
    appTitle = 'xf check — passed';
  } else if (frame < 900) {
    content = <BenchmarkScene f={frame - 840} />;
    appTitle = 'xf.dataformtools.com · Benchmarks';
  } else {
    content = <LogoBloomScene f={frame - 900} />;
    appTitle = 'xf';
  }

  return (
    <AbsoluteFill style={{ backgroundColor: C.bg, color: C.fg, display: 'flex', flexDirection: 'column', overflow: 'hidden' }}>
      <style>{fontCss}</style>
      {frame < 900 && <MenuBar app={appTitle} />}
      {content}
    </AbsoluteFill>
  );
};
