import * as React from 'react';
import { colors, fonts, fontSize, spacing } from '@argoplane/shared';

/** A line in gray that says where values come from and what is missing. */
export const SourceHint: React.FC<{ children: React.ReactNode }> = ({ children }) => (
  <div style={{ margin: `${spacing[2]}px 0`, fontSize: fontSize.xs, fontFamily: fonts.mono, color: colors.gray500 }}>
    {children}
  </div>
);
