import React from 'react';
import { Composition } from 'remotion';
import { MacBookScreen } from './MacBookScreen';
import { EndCard } from './EndCard';

export const RemotionRoot: React.FC = () => {
  return (
    <>
      <Composition
        id="MacBookScreen"
        component={MacBookScreen}
        durationInFrames={1020}
        fps={30}
        width={1600}
        height={1000}
      />
      <Composition
        id="EndCard"
        component={EndCard}
        durationInFrames={60}
        fps={30}
        width={1280}
        height={720}
      />
    </>
  );
};
