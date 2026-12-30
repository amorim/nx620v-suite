import React, { useState } from 'react';
import {
  ClickAwayListener,
  IconButton,
  Stack,
  Tooltip,
  type TooltipProps,
  Typography,
} from '@mui/material';
import HelpOutlineRoundedIcon from '@mui/icons-material/HelpOutlineRounded';

interface HelpTipProps {
  tip: string;
  children: React.ReactElement;
  placement?: TooltipProps['placement'];
}

/**
 * Envolve controles (botoes, chips, switches) com tooltip no hover (desktop)
 * e long-press confortavel no mobile (350 ms para abrir, 4,5 s aberto).
 */
export const HelpTip: React.FC<HelpTipProps> = ({ tip, children, placement = 'top' }) => {
  if (!tip) return children;
  return (
    <Tooltip
      title={tip}
      arrow
      placement={placement}
      enterDelay={250}
      enterTouchDelay={350}
      leaveTouchDelay={4500}
      slotProps={{
        tooltip: {
          sx: {
            maxWidth: 290,
            fontSize: '0.75rem',
            lineHeight: 1.4,
          },
        },
      }}
    >
      {children}
    </Tooltip>
  );
};

interface HelpBadgeProps {
  tip: string;
  placement?: TooltipProps['placement'];
}

/**
 * Icone discreto (?) que abre o tooltip no hover (desktop) e em 1 toque seguro
 * no mobile (sem propagar clique para switches ou botoes pais).
 */
export const HelpBadge: React.FC<HelpBadgeProps> = ({ tip, placement = 'top' }) => {
  const [open, setOpen] = useState(false);
  if (!tip) return null;

  return (
    <ClickAwayListener onClickAway={() => setOpen(false)}>
      <span
        style={{ display: 'inline-flex', alignItems: 'center' }}
        onClick={(e) => {
          e.stopPropagation();
          e.preventDefault();
        }}
      >
        <Tooltip
          title={tip}
          arrow
          placement={placement}
          open={open}
          onClose={() => setOpen(false)}
          onOpen={() => setOpen(true)}
          enterDelay={200}
          enterTouchDelay={0}
          leaveTouchDelay={5000}
          slotProps={{
            tooltip: {
              sx: {
                maxWidth: 290,
                fontSize: '0.75rem',
                lineHeight: 1.4,
              },
            },
          }}
        >
          <IconButton
            size="small"
            tabIndex={-1}
            aria-label={tip}
            onClick={(e) => {
              e.stopPropagation();
              e.preventDefault();
              setOpen((v) => !v);
            }}
            sx={{
              p: 0.25,
              ml: 0.25,
              color: 'text.secondary',
              opacity: 0.72,
              '&:hover': { opacity: 1, color: 'primary.main' },
            }}
          >
            <HelpOutlineRoundedIcon sx={{ fontSize: 15 }} />
          </IconButton>
        </Tooltip>
      </span>
    </ClickAwayListener>
  );
};

interface HelpLabelProps {
  label: React.ReactNode;
  tip: string;
  subtitle?: React.ReactNode;
  variant?: 'body2' | 'caption' | 'subtitle2';
}

/**
 * Rotulo padrao com icone discreto (?) e suporte a hover + long-press + toque seguro.
 */
export const HelpLabel: React.FC<HelpLabelProps> = ({
  label,
  tip,
  subtitle,
  variant = 'body2',
}) => (
  <HelpTip tip={tip}>
    <Stack>
      <Stack direction="row" alignItems="center" spacing={0.25}>
        <Typography variant={variant} component="span">
          {label}
        </Typography>
        <HelpBadge tip={tip} />
      </Stack>
      {subtitle && (
        <Typography variant="caption" color="text.secondary">
          {subtitle}
        </Typography>
      )}
    </Stack>
  </HelpTip>
);
