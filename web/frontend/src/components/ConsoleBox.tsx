import React from 'react';
import { Box } from '@mui/material';

interface ConsoleBoxProps {
  children: React.ReactNode;
  maxHeight?: number | string;
  minHeight?: number | string;
}

export const ConsoleBox: React.FC<ConsoleBoxProps> = ({ children, maxHeight = 220, minHeight = 72 }) => (
  <Box
    component="pre"
    sx={(t) => ({
      m: 0,
      p: 1.5,
      borderRadius: 3,
      bgcolor: t.m3.surfaceContainerLowest,
      border: `1px solid ${t.m3.outlineVariant}`,
      color: t.m3.onSurface,
      fontFamily: t.m3.monoFont,
      fontSize: '0.76rem',
      lineHeight: 1.45,
      whiteSpace: 'pre-wrap',
      wordBreak: 'break-word',
      overflowY: 'auto',
      maxHeight,
      minHeight,
    })}
  >
    {children}
  </Box>
);
