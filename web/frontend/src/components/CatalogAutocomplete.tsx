import React from 'react';
import { Autocomplete, Box, Chip, TextField, Typography } from '@mui/material';
import type { CatalogItem } from '../types/api';

interface CatalogAutocompleteProps {
  label?: string;
  placeholder?: string;
  value: string;
  onChange: (val: string, item?: CatalogItem) => void;
  options: CatalogItem[];
  onEnter?: () => void;
  mono?: boolean;
  fullWidth?: boolean;
  sx?: object;
}

export const CatalogAutocomplete: React.FC<CatalogAutocompleteProps> = ({
  label,
  placeholder,
  value,
  onChange,
  options,
  onEnter,
  mono = true,
  fullWidth = true,
  sx,
}) => {
  return (
    <Autocomplete<CatalogItem, false, false, true>
      freeSolo
      size="small"
      fullWidth={fullWidth}
      options={options}
      inputValue={value}
      onInputChange={(_e, newVal, reason) => {
        if (reason !== 'reset') onChange(newVal);
      }}
      onChange={(_e, val) => {
        if (typeof val === 'string') {
          onChange(val);
        } else if (val) {
          onChange(val.cmd, val);
        }
      }}
      getOptionLabel={(opt) => (typeof opt === 'string' ? opt : opt.cmd)}
      filterOptions={(opts, state) => {
        const tokens = state.inputValue.trim().toLowerCase().split(/\s+/).filter(Boolean);
        if (!tokens.length) return opts.slice(0, 120);
        return opts
          .filter((o) => {
            const hay = `${o.cmd} ${o.desc || ''} ${o.cat || ''} ${o.hint || ''}`.toLowerCase();
            return tokens.every((t) => hay.includes(t));
          })
          .slice(0, 120);
      }}
      renderOption={(props, opt) => {
        const { key, ...rest } = props;
        const isDanger = /PERIGO|NVRAM/i.test(opt.cat || '');
        return (
          <Box component="li" key={key} {...rest} sx={{ display: 'block !important', py: 0.75 }}>
            <Box sx={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 1 }}>
              <Typography
                variant="body2"
                sx={{ fontFamily: (t) => t.m3.monoFont, fontWeight: 600, fontSize: '0.8rem' }}
              >
                {opt.cmd}
              </Typography>
              <Box sx={{ display: 'flex', gap: 0.5, alignItems: 'center', flexShrink: 0 }}>
                {opt.hint && (
                  <Typography variant="caption" color="text.secondary" sx={{ fontFamily: (t) => t.m3.monoFont }}>
                    {opt.hint}
                  </Typography>
                )}
                {opt.cat && (
                  <Chip
                    size="small"
                    label={opt.cat}
                    sx={(t) => ({
                      height: 20,
                      fontSize: '0.68rem',
                      bgcolor: isDanger ? t.m3.errorContainer : t.m3.secondaryContainer,
                      color: isDanger ? t.m3.onErrorContainer : t.m3.onSecondaryContainer,
                    })}
                  />
                )}
              </Box>
            </Box>
            {opt.desc && (
              <Typography variant="caption" color="text.secondary" sx={{ display: 'block', mt: 0.25 }}>
                {opt.desc}
              </Typography>
            )}
          </Box>
        );
      }}
      renderInput={(params) => (
        <TextField
          {...params}
          label={label}
          placeholder={placeholder}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && onEnter) {
              // Let autocomplete pick highlighted option first if popup is open
              const listbox = document.querySelector('[role="listbox"] [aria-selected="true"], [role="listbox"] .Mui-focused');
              if (!listbox) {
                e.preventDefault();
                onEnter();
              }
            }
          }}
          slotProps={{
            htmlInput: {
              ...params.inputProps,
              style: mono ? { fontFamily: "'JetBrains Mono', Consolas, monospace", fontSize: '0.82rem' } : undefined,
            },
          }}
        />
      )}
      sx={sx}
    />
  );
};
