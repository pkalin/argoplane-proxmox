import * as React from 'react';
import { colors, fonts, fontSize, radius, spacing } from '@argoplane/shared';

/** A one-line notice above the data: a warning, or an error in red. */
export const Note: React.FC<{ error?: boolean; children: React.ReactNode }> = ({ error, children }) => (
  <div role={error ? 'alert' : 'status'} style={{
    padding: `${spacing[1]}px ${spacing[3]}px`,
    marginBottom: spacing[3],
    backgroundColor: error ? colors.redLight : colors.yellowLight,
    border: `1px solid ${error ? colors.red : colors.yellow}`,
    borderRadius: radius.md,
    color: error ? colors.redText : colors.yellowText,
    fontFamily: fonts.mono,
    fontSize: fontSize.xs,
  }}>
    {children}
  </div>
);
