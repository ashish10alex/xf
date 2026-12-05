import React from 'react';
import { Composition } from 'remotion';
import { MacBookScreen } from './MacBookScreen';
import { EndCard } from './EndCard';

export const RemotionRoot: React.FC = () => {
  return (
    <>
      {/* 818 frames @ 24fps = 34.083s (exact final synth cutoff at 34.09s) */}
      <Composition
        id="MacBookScreen"
        component={MacBookScreen}
        durationInFrames={818}
        fps={24}
        width={1600}
        height={1000}
      />
      {/* 46 frames @ 24fps = 1.917s (total = 864 frames = 36.000s exact) */}
      <Composition
        id="EndCard"
        component={EndCard}
        durationInFrames={46}
        fps={24}
        width={1920}
        height={1080}
      />
    </>
  );
};
