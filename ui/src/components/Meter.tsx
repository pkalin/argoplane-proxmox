import * as React from 'react';
import { colors } from '@argoplane/shared';

/** A small bar with its value next to it. */
export const Meter: React.FC<{ fraction?: number; children: React.ReactNode }> = ({ fraction, children }) => (
  <div style={{ display: 'flex', flexDirection: 'column', gap: 4, minWidth: 90 }}>
    <span style={{ whiteSpace: 'nowrap' }}>{children}</span>
    <span style={{ height: 3, background: colors.gray200, display: 'block' }}>
      <span style={{
        display: 'block', height: '100%', background: colors.orange500, transition: 'width 0.3s',
        width: `${Math.min(1, Math.max(0, fraction || 0)) * 100}%`,
      }} />
    </span>
  </div>
);
