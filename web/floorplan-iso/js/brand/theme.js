// Which theme the page shows, and setting it on the document, as Backstage
// does: data-theme-mode (light or dark) and data-theme-name (the theme's id)
// on <html>. With neither set the stylesheet follows the system's mode,
// which is what Auto means.
//
// boot.js repeats the essentials as a classic script so the choice is on the
// document before the first paint; the storage keys here must match it.

import { BUILTIN_THEMES } from './tokens.js';

export const AUTO = 'auto';
// CHOICE_KEY holds the user's pick: AUTO or a theme id. THEMES_KEY caches the
// themes' ids and modes, so boot.js can set a brand theme's mode before the
// brand has been fetched.
export const CHOICE_KEY = 'spaceweave-theme';
export const THEMES_KEY = 'spaceweave-themes';

/**
 * resolveTheme says what to put on the document for a choice.
 * @param {string|null} choice  AUTO, a theme id, or nothing stored
 * @param {{id: string, mode: string}[]} themes  every theme on offer
 * @returns {{name: string|null, mode: string|null}}  nulls for Auto
 */
export function resolveTheme(choice, themes = BUILTIN_THEMES) {
  const theme = themes.find((t) => t.id === choice);
  return theme ? { name: theme.id, mode: theme.mode } : { name: null, mode: null };
}

// applyTheme sets (or, for Auto, clears) the attributes on root.
export function applyTheme(root, { name, mode }) {
  for (const [attr, value] of [['data-theme-name', name], ['data-theme-mode', mode]]) {
    if (value) root.setAttribute(attr, value);
    else root.removeAttribute(attr);
  }
}

// readChoice is the stored pick, AUTO when there is none or storage is
// unavailable (a private window, a sandboxed frame).
export function readChoice(storage) {
  try {
    return storage?.getItem(CHOICE_KEY) || AUTO;
  } catch {
    return AUTO;
  }
}

// remember stores the pick and the themes boot.js needs to resolve it.
export function remember(storage, choice, themes) {
  try {
    storage?.setItem(CHOICE_KEY, choice);
    storage?.setItem(THEMES_KEY, JSON.stringify(themes.map(({ id, mode }) => ({ id, mode }))));
  } catch {
    // The pick still applies to this page; it just won't outlive it.
  }
}

// effectiveMode is the mode actually showing: the theme's, or the system's
// under Auto.
export function effectiveMode(resolved, prefersDark) {
  return resolved.mode ?? (prefersDark ? 'dark' : 'light');
}
