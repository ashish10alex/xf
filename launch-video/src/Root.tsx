import React from 'react';
import { Composition } from 'remotion';
import { MacBookScreen } from './MacBookScreen';
import { EndCard } from './EndCard';

export const RemotionRoot: React.FC = () => {
  return (
    <>
      {/* 804 frames @ 24fps = 33.500s (clean settle into 2.50s EndCard) */}
      <Composition
        id="MacBookScreen"
        component={MacBookScreen}
        durationInFrames={804}
        fps={24}
        width={1600}
        height={1000}
      />
      {/* 60 frames @ 24fps = 2.500s (total = 864 frames = 36.000s exact) */}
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
