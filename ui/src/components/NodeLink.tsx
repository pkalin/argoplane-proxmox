import * as React from 'react';
import { colors } from '@argoplane/shared';
import { Kind, navigate, nodeUrl } from '../nodeLink';

interface Props {
  kind: Kind;
  namespace: string;
  name: string;
  children?: React.ReactNode;
}

export const NodeLink: React.FC<Props> = ({ kind, namespace, name, children }) => {
  const url = nodeUrl(window.location, kind, namespace, name);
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
      {children || name}
    </a>
  );
};
