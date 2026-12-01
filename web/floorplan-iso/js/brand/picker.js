// The theme menu in the masthead: Auto, then every theme on offer, as
// radio items. Choosing one applies it, remembers it, and tells the page so
// the model can re-read its palette. Another tab's choice is followed too.

import { applyTheme, AUTO, CHOICE_KEY, readChoice, remember, resolveTheme } from './theme.js';

/**
 * @param {{
 *   button: HTMLButtonElement, menu: HTMLElement, root?: HTMLElement,
 *   storage?: Storage, themes: {id: string, title: string, mode: string}[],
 *   onChange?: (choice: string) => void,
 * }} options
 */
export function createThemePicker({ button, menu, root = document.documentElement, storage = window.localStorage, themes, onChange = () => {} }) {
  let offered = themes;
  // wanted is the user's pick; choice is what shows. They differ while the
  // pick isn't on offer: a brand theme before the brand has loaded, or one
  // an edit removed. The pick is kept, so it returns with its theme.
  let wanted = readChoice(storage);
  let choice = AUTO;

  const offeredHas = (id) => id === AUTO || offered.some((t) => t.id === id);

  function apply({ store = true, notify = true, keepRoot = false } = {}) {
    choice = offeredHas(wanted) ? wanted : AUTO;
    if (!keepRoot) applyTheme(root, resolveTheme(choice, offered));
    if (store) remember(storage, wanted, offered);
    draw();
    if (notify) onChange(choice);
  }

  function draw() {
    menu.replaceChildren(...[{ id: AUTO, title: 'Auto (match system)' }, ...offered].map((t) => {
      const item = document.createElement('button');
      item.type = 'button';
      item.setAttribute('role', 'menuitemradio');
      item.setAttribute('aria-checked', String(t.id === choice));
      item.dataset.theme = t.id;
      item.textContent = t.title;
      return item;
    }));
  }

  const items = () => [...menu.querySelectorAll('[role="menuitemradio"]')];
  function open() {
    menu.hidden = false;
    button.setAttribute('aria-expanded', 'true');
    (items().find((i) => i.getAttribute('aria-checked') === 'true') ?? items()[0])?.focus();
  }
  function close({ refocus = true } = {}) {
    if (menu.hidden) return;
    menu.hidden = true;
    button.setAttribute('aria-expanded', 'false');
    if (refocus) button.focus();
  }

  button.addEventListener('click', () => (menu.hidden ? open() : close()));
  menu.addEventListener('click', (event) => {
    const item = event.target.closest('[role="menuitemradio"]');
    if (!item) return;
    wanted = item.dataset.theme;
    apply();
    close();
  });
  menu.addEventListener('keydown', (event) => {
    const list = items();
    const at = list.indexOf(document.activeElement);
    const step = { ArrowDown: 1, ArrowUp: -1 }[event.key];
    if (step) {
      event.preventDefault();
      list[(at + step + list.length) % list.length]?.focus();
    } else if (event.key === 'Home' || event.key === 'End') {
      event.preventDefault();
      (event.key === 'Home' ? list[0] : list.at(-1))?.focus();
    } else if (event.key === 'Escape' || event.key === 'Tab') {
      close({ refocus: event.key === 'Escape' });
    }
  });
  document.addEventListener('pointerdown', (event) => {
    if (!menu.hidden && !menu.contains(event.target) && !button.contains(event.target)) close({ refocus: false });
  });
  window.addEventListener('storage', (event) => {
    if (event.key !== CHOICE_KEY) return;
    wanted = readChoice(storage);
    apply({ store: false });
  });

  // The page is drawn after this, in whatever theme it starts in. A pick
  // not yet on offer keeps what boot.js set from its cache of the themes,
  // so a brand theme doesn't flash to Auto while the brand loads.
  apply({ store: false, notify: false, keepRoot: !offeredHas(wanted) });
  return {
    get choice() { return choice; },
    // setThemes offers a new list (a brand loaded or edited), keeping the
    // pick if it is still there.
    setThemes(next) {
      offered = next;
      apply();
    },
    select(id) {
      wanted = id;
      apply();
    },
  };
}
