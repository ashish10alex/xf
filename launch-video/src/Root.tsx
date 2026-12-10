import React from 'react';
import { Composition } from 'remotion';
import { MacBookScreen } from './MacBookScreen';
import { EndCard } from './EndCard';

export const RemotionRoot: React.FC = () => {
  return (
    <>
      {/* 996 frames @ 24fps = 41.500s (includes 8.00s xf web & xf app showcase -> clean settle into 2.50s EndCard) */}
      <Composition
        id="MacBookScreen"
        component={MacBookScreen}
        durationInFrames={996}
        fps={24}
        width={1600}
        height={1000}
      />
      {/* 60 frames @ 24fps = 2.500s (total = 1056 frames = 44.000s exact) */}
      <Composition
        id="EndCard"
        component={EndCard}
        durationInFrames={60}
        fps={24}
        width={1920}
        height={1080}
      />
    </>
  );
};
