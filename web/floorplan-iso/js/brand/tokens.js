// The page tokens a brand may set, by the name a theme gives them, and the
// themes every installation has. The model's materials are not here: skins
// (js/skins.js) own those, so a brand recolours the page round the model and
// never the model itself.
//
// internal/branding/core keeps the same list to validate and render themes;
// a test reads both, so adding a token means adding it in both places.

export const BRAND_TOKENS = {
  bg: '--bg',
  bgStage: '--bg-stage',
  panel: '--panel',
  ink: '--ink',
  muted: '--muted',
  line: '--line',
  accent: '--accent',
  accentInk: '--accent-ink',
  danger: '--danger',
  edge: '--edge',
  mastheadBg: '--masthead-bg',
  mastheadInk: '--masthead-ink',
  font: '--font-ui',
  radius: '--radius',
};

// The built-in themes: the stylesheet's own light and dark palettes. A brand
// adds its themes after these.
export const BUILTIN_THEMES = [
  { id: 'light', title: 'Light', mode: 'light' },
  { id: 'dark', title: 'Dark', mode: 'dark' },
];
