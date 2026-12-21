import * as React from 'react';
import { colors } from '@argoplane/shared';
import { machineUrl, navigate } from '../nodeLink';

export const MachineLink: React.FC<{ namespace: string; name: string }> = ({ namespace, name }) => {
  const url = machineUrl(window.location, namespace, name);
  return (
    <a
      href={url}
      style={{ color: colors.blueText }}
      onClick={(e) => {
        // Leave new tab, new window and download to the browser.
        if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        navigate(url);
      }}
    >
      {name}
    </a>
  );
};
