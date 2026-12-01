// The brand's identity on the page: product name, tagline, logos, help link
// and the themes the picker offers. The brand comes from GET
// /api/v1/branding; a static site has no such route and keeps Spaceweave's
// own identity.

import { BUILTIN_THEMES } from './tokens.js';

export const BRANDING_URL = '/api/v1/branding';
const PRODUCT = 'Spaceweave';
const TAGLINE = 'Floor plan workspace';

// The page's own title after the name; must match index.html's <title>.
const TITLE_SUFFIX = ' · Floor plans';

// A logo link must be one of the brand's assets; anything else (from a
// tampered reply) is ignored rather than loaded.
const ASSET = /^\/api\/v1\/branding\/assets\/[0-9a-f]{64}$/;

const logoUrl = (logo) => (logo && ASSET.test(logo.url) ? logo.url : null);

function supportLink(support) {
  if (!support?.url) return null;
  try {
    const url = new URL(support.url);
    if (url.protocol !== 'https:' && url.protocol !== 'http:') return null;
    return { url: url.href, label: support.label || 'Help' };
  } catch {
    return null;
  }
}

/**
 * identityView is what the masthead and window title show for a brand.
 * @param {object|null} brand  the GET /api/v1/branding reply, or null
 */
export function identityView(brand) {
  const name = brand?.name || PRODUCT;
  return {
    name,
    title: name + TITLE_SUFFIX,
    tagline: brand?.tagline || (brand?.name ? '' : TAGLINE),
    full: logoUrl(brand?.logos?.full),
    icon: logoUrl(brand?.logos?.icon),
    support: supportLink(brand?.support),
  };
}

// themesFor is the picker's list: the brand's themes when it has any (they
// replace Light and Dark, as a Backstage app's themes do), else the built-in
// pair.
export function themesFor(brand) {
  const themes = (brand?.themes ?? []).map(({ id, title, mode }) => ({ id, title, mode }));
  return themes.length ? themes : BUILTIN_THEMES;
}

/**
 * applyIdentity puts a view on the page. Text goes in as text, links as
 * attributes, so nothing in a brand is parsed as markup.
 * @param {Document} doc
 * @param {ReturnType<typeof identityView>} view
 * @param {Element | null} [brand] the brand block to fill; the masthead's by default
 */
export function applyIdentity(doc, view, brand = doc.querySelector('.masthead .brand')) {
  doc.title = view.title;
  if (!brand) return;
  brand.querySelector('h1').textContent = view.name;
  const tagline = brand.querySelector('p');
  tagline.textContent = view.tagline;
  tagline.hidden = !view.tagline;

  // The logo: the full one, the icon standing in on narrow screens (and
  // when it is the only one); without either, the drawn hexagon.
  brand.querySelector('.logo')?.remove();
  const mark = brand.querySelector('.mark');
  const src = view.full || view.icon;
  mark.hidden = Boolean(src);
  if (src) {
    const picture = doc.createElement('picture');
    picture.className = 'logo';
    if (view.full && view.icon) {
      const narrow = doc.createElement('source');
      narrow.setAttribute('media', '(max-width: 720px)');
      narrow.setAttribute('srcset', view.icon);
      picture.append(narrow);
    }
    const img = doc.createElement('img');
    img.setAttribute('src', src);
    img.setAttribute('alt', '');
    picture.append(img);
    mark.after(picture);
  }

  brand.querySelector('.support-link')?.remove();
  if (view.support) {
    const a = doc.createElement('a');
    a.className = 'support-link';
    a.setAttribute('href', view.support.url);
    a.setAttribute('target', '_blank');
    a.setAttribute('rel', 'noopener noreferrer');
    a.textContent = view.support.label;
    brand.append(a);
  }
}

// loadBrand fetches the brand, null when the server doesn't serve one.
export async function loadBrand(fetchImpl = globalThis.fetch) {
  try {
    const res = await fetchImpl(BRANDING_URL, { headers: { Accept: 'application/json' } });
    if (!res.ok) return null;
    return await res.json();
  } catch {
    return null;
  }
}
