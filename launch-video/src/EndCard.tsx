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
  font-family: "Newsreader";
  src: url("${staticFile('fonts/newsreader-text.woff2')}") format("woff2");
  font-weight: 400;
}
@font-face {
  font-family: "Newsreader Display";
  src: url("${staticFile('fonts/newsreader-display-italic.woff2')}") format("woff2");
  font-weight: 400;
  font-style: italic;
}
`;

export const EndCard: React.FC = () => {
  const frame = useCurrentFrame();
  const { fps, width } = useVideoConfig();
  const resScale = width / 1280;

  const badgeScale = spring({ frame, fps, config: { damping: 14, stiffness: 200 } });
  const copyOpacity = interpolate(frame, [4, 16], [0, 1], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });
  const copyY = interpolate(frame, [4, 18], [16, 0], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });
  const fadeOut = interpolate(frame, [48, 59], [1, 0], { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' });

  return (
    <AbsoluteFill
      style={{
        backgroundColor: '#0b0d0c',
        color: '#ecf1ec',
        fontFamily: '"Martian Mono", monospace',
        justifyContent: 'center',
        alignItems: 'center',
        overflow: 'hidden',
      }}
    >
      <style>{fontCss}</style>
      {/* Subtle engineered ledger grid + phosphor glow */}
      <div
        style={{
          position: 'absolute',
          inset: 0,
          backgroundImage:
            'radial-gradient(48% 55% at 50% 42%, rgba(110, 214, 130, 0.16), transparent 72%), linear-gradient(rgba(236, 241, 236, 0.03) 1px, transparent 1px), linear-gradient(90deg, rgba(236, 241, 236, 0.03) 1px, transparent 1px)',
          backgroundSize: `100% 100%, ${44 * resScale}px ${44 * resScale}px, ${44 * resScale}px ${44 * resScale}px`,
        }}
      />

      <div
        style={{
          position: 'relative',
          display: 'flex',
          flexDirection: 'column',
          alignItems: 'center',
          textAlign: 'center',
          gap: 24,
          opacity: fadeOut,
          transform: `scale(${resScale})`,
        }}
      >
        {/* xf badge */}
        <div
          style={{
            width: 96,
            height: 96,
            borderRadius: 22,
            backgroundColor: '#1a7f37',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            fontSize: 50,
            fontWeight: 700,
            color: '#ffffff',
            letterSpacing: '-0.04em',
            transform: `scale(${badgeScale})`,
            boxShadow: '0 0 60px rgba(26, 127, 55, 0.55), inset 0 1px 0 rgba(255,255,255,0.28)',
          }}
        >
          xf
        </div>

        {/* Headline */}
        <div
          style={{
            opacity: copyOpacity,
            transform: `translateY(${copyY}px)`,
            display: 'flex',
            flexDirection: 'column',
            alignItems: 'center',
            gap: 14,
          }}
        >
          <div
            style={{
              fontSize: 44,
              fontWeight: 600,
              letterSpacing: '-0.03em',
              lineHeight: 1.12,
              maxWidth: 960,
            }}
          >
            Ship{' '}
            <span
              style={{
                fontFamily: '"Newsreader Display", Georgia, serif',
                fontStyle: 'italic',
                fontWeight: 400,
                color: '#9de3a2',
                fontSize: 50,
              }}
            >
              reliable
            </span>{' '}
            data pipelines,
            <br />
            <span style={{ color: '#9de3a2' }}>by agents and humans.</span>
          </div>

          <div
            style={{
              fontFamily: '"Fragment Mono", monospace',
              fontSize: 18,
              color: '#95a098',
              letterSpacing: '0.02em',
              marginTop: 4,
            }}
          >
            Dataform · dbt · BigQuery · Databricks · Snowflake
          </div>

          {/* Install Pill + URL */}
          <div
            style={{
              marginTop: 14,
              display: 'flex',
              alignItems: 'center',
              gap: 24,
            }}
          >
            <div
              style={{
                padding: '13px 22px',
                borderRadius: 10,
                backgroundColor: '#121614',
                border: '1px solid #2c352f',
                fontFamily: '"Fragment Mono", monospace',
                fontSize: 18,
                color: '#ecf1ec',
                boxShadow: 'inset 0 1px 0 rgba(255,255,255,0.06)',
              }}
            >
              <span style={{ color: '#7d887f', marginRight: 10 }}>$</span>
              brew install --cask ashish10alex/tap/xf
            </div>
            <div
              style={{
                fontFamily: '"Fragment Mono", monospace',
                fontSize: 19,
                color: '#9de3a2',
              }}
            >
              xf.dataformtools.com
            </div>
          </div>
        </div>
      </div>
    </AbsoluteFill>
  );
};
