// The pointer on the WebGL picture. The canvas has no element per room or
// desk to listen on, so the listeners sit on the <svg> above it and ask the
// renderer what is at the pointer's pixel. They sit beside the zoom
// behaviour and replace none of it: a pan's closing click is swallowed
// before it gets here, as it is before it reaches a path of the SVG.

// attachPointer adds the listeners and returns a function that removes them.
// renderer.pick(clientX, clientY) answers { itemId, deskId, roomId };
// deskState is createDeskState's; hooks are the scene's; roomOf(id) is the
// room record the hooks take. paused() is true while a gesture is in
// progress: hover work waits for it to end, as the SVG renderer's does, and
// a click is answered at any time. doc is the document and frame the
// animation frame request, passed in so a test can stand in for both.
export function attachPointer({ svg, doc, renderer, deskState, hooks, roomOf, paused, frame = requestAnimationFrame }) {
  let latest = null;
  let waiting = false;
  let detached = false;
  // Whether the scene was last told of a room under the pointer. Its hook
  // hides the tooltip when told of none, so it is told once on the way out
  // and not on every move over a desk, whose tooltip that would take away.
  let overRoom = false;

  const mark = (over) => {
    if (over) svg.dataset.over = over;
    else delete svg.dataset.over;
  };
  const leaveRoom = (event) => {
    if (!overRoom) return;
    overRoom = false;
    hooks.onRoomHover(null, event);
  };
  // The desk rules hide the tooltip whenever no desk is hovered, so they are
  // told of none only when one was: a room's tooltip is shown in between.
  const leaveDesk = () => {
    if (deskState.hovered !== null) deskState.hover(null, null);
  };
  const deskTarget = (id) => [...svg.querySelectorAll('[data-desk-target]')].find((node) => node.dataset.deskId === id);
  const blurDesk = () => {
    const active = doc.activeElement;
    if (active?.hasAttribute?.('data-desk-target') && svg.contains(active)) active.blur();
  };

  function hoverAt(event) {
    const { itemId, deskId, roomId } = renderer.pick(event.clientX, event.clientY);
    if (deskId !== null) {
      leaveRoom(event);
      deskState.hover(deskId, event);
      mark('desk');
      return;
    }
    leaveDesk();
    const room = roomId === null ? null : roomOf(roomId) ?? null;
    // Told on every move inside a room, because the tooltip follows the
    // pointer, and because a gesture can end with the pointer already in one.
    if (room) { overRoom = true; hooks.onRoomHover(room, event); } else leaveRoom(event);
    mark(room ? 'room' : itemId !== null ? 'item' : null);
  }

  // A pick waits for the graphics card, so moves are answered once a frame,
  // at the latest position. A move with a button down is a drag, not a
  // hover: a pick on every frame of one would cost a read each.
  function onMove(event) {
    latest = event.buttons ? null : event;
    if (waiting || !latest) return;
    waiting = true;
    frame(() => {
      waiting = false;
      const event = latest;
      latest = null;
      if (detached || !event || paused()) return;
      hoverAt(event);
    });
  }

  // Cleared whether paused or not, so nothing stays highlighted behind a
  // pointer that has left during a gesture.
  function onLeave(event) {
    latest = null;
    leaveDesk();
    leaveRoom(event);
    mark(null);
  }

  // A click is picked at once: it is rare, and it must land on what is
  // under it even while the floor glides or straight after a wheel step.
  function onClick(event) {
    if (event.defaultPrevented) return;
    const { deskId, roomId } = renderer.pick(event.clientX, event.clientY);
    if (deskId !== null) {
      deskState.select(deskId === deskState.selected ? null : deskId);
      // The keyboard carries on from the desk that was clicked.
      deskTarget(deskId)?.focus({ preventScroll: true });
      return;
    }
    blurDesk();
    deskState.select(null);
    const room = roomId === null ? null : roomOf(roomId) ?? null;
    if (room) hooks.onRoomSelect(room);
    else hooks.onClear();
  }

  function onKey(event) {
    if (event.key !== 'Escape' || event.defaultPrevented || doc.querySelector('dialog[open]')) return;
    deskState.select(null);
    deskState.hover(null, null);
    blurDesk();
  }

  svg.addEventListener('pointermove', onMove);
  svg.addEventListener('pointerleave', onLeave);
  svg.addEventListener('click', onClick);
  doc.addEventListener('keydown', onKey);
  return () => {
    detached = true;
    svg.removeEventListener('pointermove', onMove);
    svg.removeEventListener('pointerleave', onLeave);
    svg.removeEventListener('click', onClick);
    doc.removeEventListener('keydown', onKey);
    mark(null);
  };
}
