// The WebGL2 renderer: blocks are sent to the graphics card once, and each
// frame sends only numbers. The view angle, pan and zoom are one matrix; wall
// height, cut height and build progress are uniforms; which walls are cut is
// a small texture; the doors and furniture toggles choose which ranges are
// drawn. Depth comes from the depth buffer, so nothing is sorted. Outlines
// are a second program over one record per edge, drawn after the faces.
// Colours are a small texture a vertex looks its own up in, so a skin or a
// theme change rewrites that texture and no geometry. Which items are
// selected and which desk is highlighted are bits of the same small texture
// the cut walls are in, so a selection of any size is one small upload.
// What is under the pointer is read from one pixel, drawn again in
// reference numbers (picking.js), so nothing is tested shape by shape.
// A drag of furniture rewrites the moved items' bytes where they lie in the
// buffers; only an item added, removed or reshaped rebuilds them all.
// The sketch skin's hatching is worked out per pixel by the block shader, so
// it is two uniforms and stays on while the picture moves; the wobble and
// the glow are the stylesheet's, applied to the finished canvas at rest.
//
// A frame is painted in this order: the ground (shadow, slab, floors, the
// highlighted room's tint), which lies under every block and so needs no
// depth test; the opaque blocks; their outlines and the accent outline of a
// highlighted desk; and last the glazing, blended over all of it without
// writing depth.
//
// createGlRenderer needs a WebGL2 context and no DOM, so Node tests drive it
// with a recording stand-in. mountGlRenderer is the part that touches the
// page.

import { PX_PER_M, SELECTED_BRIGHTNESS, SELECTED_SATURATION } from '../frame.js';
import { floorFootprint } from '../geometry.js';
import {
  EDGE_BYTES, EDGE_LAYOUT, VERTEX_BYTES, VERTEX_LAYOUT, blockMesh, createRefs, edgeRecords, writeItem, writeItemEdges,
} from './buffers.js';
import { COLOUR_ROW, colourTable, toRgba } from './colours.js';
import { SHADOW_OFFSETS, groundMesh } from './ground.js';
import { canvasSize, clipMatrix, depthRangeOf, pictureMatrix } from './matrix.js';
import { createGpuTimer } from './gpu-timer.js';
import { createPicker, decodeRef, multiply, pickMatrix } from './picking.js';
import {
  EDGE_ATTRIBUTES, EDGE_FRAGMENT, EDGE_VERTEX, FACE_ATTRIBUTES, FACE_FRAGMENT, FACE_VERTEX, PICK_FRAGMENT, PICK_VERTEX,
  STATE, STATE_WIDTH,
} from './shaders.js';
import { WALL_BUILD_HEIGHT, shaderSpan } from './span.js';

// The passes that draw blocks, in drawing order. Later passes are added
// around them under other names; debug.only = 'blocks' keeps just these.
const BLOCK_PASSES = ['walls', 'leaves', 'furniture'];
// The outline passes and the block pass each takes its records and its
// toggle from; debug.only = 'edges' keeps just these.
const EDGE_PASSES = [['wall-edges', 'walls'], ['leaf-edges', 'leaves'], ['furniture-edges', 'furniture']];

// What every program that places blocks is given each frame.
const PLACING = ['uMatrix', 'uToViewer', 'uMetre', 'uScreenOffset', 'uWallHeight', 'uCutHeight', 'uBuild', 'uState'];
const FACE_UNIFORMS = [
  ...PLACING, 'uTurn', 'uShade', 'uColours', 'uTileLine', 'uTileWidth', 'uAccent', 'uRoomTint', 'uSelected',
  'uPicture', 'uHatch', 'uHatchColour', 'uHatchPixel', 'uHatchOnly',
];
const EDGE_UNIFORMS = [...PLACING, 'uViewport', 'uPixelRatio', 'uEdgeWidth', 'uEdgeColour', 'uDash', 'uAccent', 'uAccentOnly'];
// The pick program places blocks and nothing else: no screen offset, because
// neither the shadow nor the tint is picked.
const PICK_UNIFORMS = ['uMatrix', 'uToViewer', 'uWallHeight', 'uCutHeight', 'uBuild', 'uState'];

// The outlines whose strength and width are the same on every skin. The
// numbers are the stylesheet's, for .base path, .floors path, .floors
// path.zone, .solids path.glass and .tiles .grid, and must be changed with
// them; widths are CSS pixels.
const SLAB_EDGE = { opacity: 0.2, width: 0.6 };
const ROOM_EDGE = { opacity: 0.18, width: 0.6 };
const ZONE_EDGE = { opacity: 0.55, width: 1.2, dash: true };
const GLASS_EDGE_OPACITY = 0.9;
const TILE_LINE_WIDTH = 0.6;
// The highlighted room's tint: the stylesheet's .hover-fill path opacity,
// and the height the scene draws that room's outline at, so the tint's edge
// lies under the outline at every zoom and not a floor's thickness below it.
const ROOM_TINT = { opacity: 0.22, height: 0.01 };

const isOpaque = (block) => block.mat !== 'glass';

// Furniture arrives as a Map from item key to that item's blocks, in item
// order. The key and not the id: an item read from a plan may have no id, and
// items grouped by a missing id would all share one reference number and
// could not be told apart.
const itemGroups = (byItem) => [...byItem].map(([key, blocks]) => ({ key, blocks }));

// Pending furniture change that means "every item may have changed".
const ALL = 'all';

// hooks is the scene's and is not called from here: pick only answers what
// is at a point, and the pointer listeners (pointer.js) decide what that
// means. parseColour reads a skin's CSS colour and
// mixColour blends two; left out, they are the page's own, which Node does
// not have. footprint and rooms are the scene's; left out, they are worked
// out from the plan as the scene does. itemOfDesk(deskId) is the key of the
// item a desk is, or null; without it no desk can be marked. deskOfItem(key)
// is the other way: the desk an item is, if it is one, so a pick can say so.
// gpu is a timer from gpu-timer.js, or null when nobody measures GPU time.
export function createGlRenderer({
  gl, plan, refs, hooks, requestFrame, parseColour, mixColour, footprint = floorFootprint(plan), rooms = plan.rooms,
  itemOfDesk = () => null, deskOfItem = () => null, gpu = null,
}) {
  const depthRange = depthRangeOf(plan);
  // Kept from before any loss: a lost context gives out no extensions, and
  // this one is how a test restores it.
  const loseExtension = gl.getExtension('WEBGL_lose_context');
  // Asked once: a lost context answers null, and a stage resized meanwhile
  // would be given a buffer of one pixel.
  const maxSize = gl.getParameter(gl.MAX_RENDERBUFFER_SIZE);

  // ---- what the renderer keeps
  // Everything on the graphics card can vanish with the context, so each
  // upload comes from an array held here and nothing is ever read back.
  const meshes = Object.fromEntries(BLOCK_PASSES.map((name) => [name, { mesh: null, blocks: 0, glassBlocks: 0, stale: true }]));
  // The ground never changes while the floor is the same, so it is built
  // here and sent with the first frame.
  const groundBytes = groundMesh({ footprint, rooms, patches: plan.floorPatches ?? [] }, refs);
  const ground = { mesh: groundBytes, edges: groundBytes.edges, stale: true };
  const slots = [ground, ...Object.values(meshes)];
  // The colour table as bytes, and the skin's other numbers, kept because a
  // restored context has forgotten its textures and uniforms.
  let colours = null;
  let skin = null;
  let stateBytes = new Uint8Array(STATE_WIDTH);
  // 'all' sends the whole texture again (new, grown or restored); a number is
  // how many rows from the top hold a changed byte; null is up to date.
  let stateStale = 'all';
  let cutRefs = [];
  let lastCut;
  // The reference numbers that carry each highlight bit, so a change clears
  // exactly the bytes the last one set and visits no others.
  let selectedRefs = new Set();
  const deskRefs = { [STATE.DESK_HOVER]: 0, [STATE.DESK_SELECTED]: 0 };
  let wallsSource = null;
  // The furniture the mesh was last built or rewritten from: what is on the
  // card, which is not always the Map of the newest frame.
  let furnitureDrawn = null;
  // What the scene has said changed in the furniture since the last frame: ALL
  // (the first frame, an undo, a skin that reshapes blocks) or the keys of
  // the items it names. A new array of blocks is not itself a change, because
  // a drag makes one every frame and only the dragged items differ.
  let furniturePending = ALL;

  let inputs = null;
  let transform = { k: 1, x: 0, y: 0 };
  let size = [1, 1];
  let ratio = 1;
  // A redraw has been asked for and no paint has happened since.
  let pending = false;
  let lost = false;
  // What the setters were last given. The selected room is kept and not
  // drawn: its tint arrives as the highlighted room, which the scene works
  // out from the hover, the selection and the room in focus.
  const held = { palette: null, roomSelection: null, hoverRoom: null };

  const debug = {
    counters: { draws: 0, geometryUploads: 0, geometryBytes: 0, stateUploads: 0, edges: 0 },
    passes: [],
    // null, 'blocks', 'edges' or 'hatch'. 'edges' also drops the depth test,
    // so a trial reads the lines alone, with none hidden behind a face that
    // is not drawn. 'hatch' draws the blocks with the hatching in place of
    // their colours, so a trial sees which faces carry it.
    only: null,
    // The palette last given, so a trial works out the colour a pixel should
    // have from the very numbers the picture was drawn with.
    palette: null,
    coverage,
    pixel,
    heights,
    itemBytes,
    clientPoint,
    // Moves the canvas and not the page's overlay, so a trial can read the
    // picture at a stated scale; the page's fit puts both back together.
    setZoom: (next) => setZoom(next),
    loseContext: () => loseExtension.loseContext(),
    restoreContext: () => loseExtension.restoreContext(),
  };

  // ---- what lives on the graphics card
  let faces = null;
  let edges = null;
  let picks = null;
  let picker = null;
  let stateTexture = null;
  let coloursTexture = null;

  function compile(type, source) {
    const shader = gl.createShader(type);
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    return shader;
  }

  function createProgram(what, vertexSource, fragmentSource, names) {
    const vertex = compile(gl.VERTEX_SHADER, vertexSource);
    const fragment = compile(gl.FRAGMENT_SHADER, fragmentSource);
    const program = gl.createProgram();
    gl.attachShader(program, vertex);
    gl.attachShader(program, fragment);
    gl.linkProgram(program);
    // A context lost in the middle reports failure for everything; that is
    // not a shader error, and the restore builds the program again.
    if (!gl.getProgramParameter(program, gl.LINK_STATUS) && !gl.isContextLost()) {
      const log = [gl.getProgramInfoLog(program), gl.getShaderInfoLog(vertex), gl.getShaderInfoLog(fragment)].filter(Boolean).join('\n');
      throw new Error(`the ${what} shaders did not build:\n${log}`);
    }
    // The program keeps its shaders alive; the handles are not needed again.
    gl.deleteShader(vertex);
    gl.deleteShader(fragment);
    return { program, uniforms: Object.fromEntries(names.map((name) => [name, gl.getUniformLocation(program, name)])) };
  }

  // The skin's numbers that hold for every pass of the block program. The
  // outline program's colour and width differ from pass to pass and are sent
  // as each is drawn.
  function sendSkin() {
    gl.useProgram(faces.program);
    gl.uniform2f(faces.uniforms.uShade, ...skin.shade);
    gl.uniform4f(faces.uniforms.uTileLine, ...skin.tileLine);
    gl.uniform1f(faces.uniforms.uHatch, skin.hatch ? 1 : 0);
    gl.uniform3f(faces.uniforms.uHatchColour, ...skin.hatchColour);
  }

  function createPrograms() {
    faces = createProgram('block', FACE_VERTEX, FACE_FRAGMENT, FACE_UNIFORMS);
    edges = createProgram('outline', EDGE_VERTEX, EDGE_FRAGMENT, EDGE_UNIFORMS);
    picks = createProgram('pick', PICK_VERTEX, PICK_FRAGMENT, PICK_UNIFORMS);
    // Made with the programs because it dies with them when a context is lost.
    picker = createPicker(gl);
    // Constants, so they are given once to each program made.
    gl.useProgram(faces.program);
    gl.uniform2f(faces.uniforms.uSelected, SELECTED_BRIGHTNESS, SELECTED_SATURATION);
    if (skin) sendSkin();
  }

  // The first table makes the texture; a later one is the same size (the
  // rooms do not change under a renderer) and is written over it.
  function uploadColours() {
    const first = !coloursTexture;
    // Unit 1 is the colours' own; unit 0 is left to the state texture.
    gl.activeTexture(gl.TEXTURE1);
    gl.bindTexture(gl.TEXTURE_2D, coloursTexture ??= gl.createTexture());
    const rows = colours.length / (COLOUR_ROW * 4);
    if (first) {
      gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA8, COLOUR_ROW, rows, 0, gl.RGBA, gl.UNSIGNED_BYTE, colours);
      // Without these the texture asks for mipmaps it has not got and reads
      // as black.
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.NEAREST);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.NEAREST);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    } else {
      gl.texSubImage2D(gl.TEXTURE_2D, 0, 0, 0, COLOUR_ROW, rows, gl.RGBA, gl.UNSIGNED_BYTE, colours);
    }
    gl.activeTexture(gl.TEXTURE0);
  }

  // Points the bound vertex array's attributes into the bound buffer, from
  // record `first` on.
  function point(attributes, stride, layout, first = 0) {
    attributes.forEach(([name, , count, type, reading], location) => {
      const offset = first * stride + layout[name];
      gl.enableVertexAttribArray(location);
      if (reading === 'integer') gl.vertexAttribIPointer(location, count, gl[type], stride, offset);
      else gl.vertexAttribPointer(location, count, gl[type], reading === 'normalised', stride, offset);
    });
  }

  // Outline records are drawn as instances, and an instanced draw always
  // starts at the first record its vertex array points at. A part of the
  // records that is drawn by itself (glazing, room outlines, zone outlines)
  // therefore has a vertex array of its own, pointing into the same buffer
  // from the part's first record.
  function edgeParts(slot) {
    const { glass, rooms: roomEdges, zones } = slot.edges;
    return glass ? { glass: glass.start } : { rooms: roomEdges.start, zones: zones.start };
  }

  function edgeArray(array, first) {
    gl.bindVertexArray(array);
    point(EDGE_ATTRIBUTES, EDGE_BYTES, EDGE_LAYOUT, first);
    // One record per edge, not per corner of its quad.
    EDGE_ATTRIBUTES.forEach((_, location) => gl.vertexAttribDivisor(location, 1));
  }

  function upload(slot) {
    const { mesh } = slot;
    // The whole mesh is going up, moved items' bytes included.
    slot.patches?.clear();
    slot.vao ??= gl.createVertexArray();
    slot.vertexBuffer ??= gl.createBuffer();
    slot.indexBuffer ??= gl.createBuffer();
    gl.bindVertexArray(slot.vao);
    gl.bindBuffer(gl.ARRAY_BUFFER, slot.vertexBuffer);
    gl.bufferData(gl.ARRAY_BUFFER, mesh.vertices, gl.STATIC_DRAW);
    point(FACE_ATTRIBUTES, VERTEX_BYTES, VERTEX_LAYOUT);
    // The index buffer binding belongs to the vertex array, so it is made
    // while the array is bound.
    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, slot.indexBuffer);
    gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, mesh.indices, gl.STATIC_DRAW);

    // The outline records go with the mesh they outline: built from the
    // same blocks, they are stale exactly when it is.
    slot.edgeVao ??= gl.createVertexArray();
    slot.edgeBuffer ??= gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, slot.edgeBuffer);
    gl.bufferData(gl.ARRAY_BUFFER, slot.edges.records, gl.STATIC_DRAW);
    edgeArray(slot.edgeVao, 0);
    // Pointed again at every upload: a rebuilt mesh moves where a part starts.
    slot.partVaos ??= {};
    for (const [part, first] of Object.entries(edgeParts(slot))) {
      edgeArray(slot.partVaos[part] ??= gl.createVertexArray(), first);
    }
    gl.bindVertexArray(null);
    slot.stale = false;
    debug.counters.geometryUploads += 1;
    debug.counters.geometryBytes += mesh.vertices.byteLength + mesh.indices.byteLength + slot.edges.records.byteLength;
  }

  // An item's moved bytes go up where they lie in the buffers already made:
  // its vertices and its outline records, one call each. The index buffer
  // stays, because moving or turning an item leaves its topology alone.
  function patch(slot) {
    const { mesh } = slot;
    for (const { vertex, edge } of slot.patches.values()) {
      const vertexAt = vertex.vertexStart * VERTEX_BYTES;
      const vertexBytes = new Uint8Array(mesh.vertices, vertexAt, vertex.vertexCount * VERTEX_BYTES);
      gl.bindBuffer(gl.ARRAY_BUFFER, slot.vertexBuffer);
      gl.bufferSubData(gl.ARRAY_BUFFER, vertexAt, vertexBytes);
      const edgeBytes = new Uint8Array(slot.edges.records, edge.start * EDGE_BYTES, edge.count * EDGE_BYTES);
      gl.bindBuffer(gl.ARRAY_BUFFER, slot.edgeBuffer);
      gl.bufferSubData(gl.ARRAY_BUFFER, edge.start * EDGE_BYTES, edgeBytes);
      debug.counters.geometryUploads += 2;
      debug.counters.geometryBytes += vertexBytes.byteLength + edgeBytes.byteLength;
    }
    slot.patches.clear();
  }

  // Brings a slot's buffers up to date with its kept arrays.
  function flush(slot) {
    if (slot.stale) upload(slot);
    else if (slot.patches?.size) patch(slot);
  }

  function uploadState() {
    gl.bindTexture(gl.TEXTURE_2D, stateTexture ??= gl.createTexture());
    if (stateStale === 'all') {
      gl.texImage2D(gl.TEXTURE_2D, 0, gl.R8UI, STATE_WIDTH, stateBytes.length / STATE_WIDTH, 0, gl.RED_INTEGER, gl.UNSIGNED_BYTE, stateBytes);
      // An integer texture cannot be filtered; without these it reads as zero.
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.NEAREST);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.NEAREST);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    } else {
      gl.texSubImage2D(gl.TEXTURE_2D, 0, 0, 0, STATE_WIDTH, stateStale, gl.RED_INTEGER, gl.UNSIGNED_BYTE,
        stateBytes.subarray(0, stateStale * STATE_WIDTH));
    }
    stateStale = null;
    debug.counters.stateUploads += 1;
  }

  // ---- bringing the kept arrays up to date
  function setMesh(name, groups) {
    const slot = meshes[name];
    slot.mesh = blockMesh(groups, refs);
    slot.edges = edgeRecords(groups, refs);
    const total = groups.reduce((n, group) => n + group.blocks.length, 0);
    slot.blocks = groups.reduce((n, group) => n + group.blocks.filter(isOpaque).length, 0);
    slot.glassBlocks = total - slot.blocks;
    slot.stale = true;
  }

  // Furniture items take reference numbers as they first appear, so the
  // texture grows by whole rows; the bytes already set are carried over.
  function fitState() {
    const rows = Math.ceil((refs.size + 1) / STATE_WIDTH);
    if (rows * STATE_WIDTH <= stateBytes.length) return;
    const grown = new Uint8Array(rows * STATE_WIDTH);
    grown.set(stateBytes);
    stateBytes = grown;
    stateStale = 'all';
  }

  function setCut(cutWalls) {
    if (!cutRefs.length && !cutWalls?.size) return;
    let top = 0;
    for (const ref of cutRefs) {
      stateBytes[ref] &= ~STATE.CUT;
      top = Math.max(top, ref);
    }
    cutRefs = [];
    for (const id of cutWalls ?? []) {
      // A wall without an id is never cut by the SVG renderer either: its
      // test is on the id's truth, not its presence.
      const ref = id ? refs.wall(id) : 0;
      if (!ref) continue;
      stateBytes[ref] |= STATE.CUT;
      cutRefs.push(ref);
      top = Math.max(top, ref);
    }
    if (stateStale !== 'all') stateStale = Math.max(stateStale ?? 0, Math.floor(top / STATE_WIDTH) + 1);
  }

  // Sets or clears one bit of one reference number's byte and says whether
  // the byte changed. Only that bit is touched: a cut wall stays cut and a
  // selected desk can be hovered as well.
  function mark(ref, bit, on) {
    const before = stateBytes[ref];
    const after = on ? before | bit : before & ~bit;
    if (after === before) return false;
    stateBytes[ref] = after;
    if (stateStale !== 'all') stateStale = Math.max(stateStale ?? 0, Math.floor(ref / STATE_WIDTH) + 1);
    return true;
  }

  // The layout editor's selection, as item keys. The work is one byte an
  // item, however many blocks it has, and the texture goes with the frame
  // asked for here; nothing else redraws the canvas after a selection.
  function setEditSelection(ids) {
    const next = new Set();
    for (const id of ids ?? []) {
      const ref = id == null ? 0 : refs.item(id);
      if (ref) next.add(ref);
    }
    // A key not drawn yet has just been given a number, perhaps past the
    // texture's last row.
    fitState();
    let changed = false;
    for (const ref of selectedRefs) if (!next.has(ref) && mark(ref, STATE.SELECTED, false)) changed = true;
    for (const ref of next) if (mark(ref, STATE.SELECTED, true)) changed = true;
    selectedRefs = next;
    if (changed) redraw();
  }

  // One desk at most carries each of the two desk bits.
  function setDesk(bit, deskId) {
    const key = deskId == null ? null : itemOfDesk(deskId);
    const ref = key == null ? 0 : refs.item(key);
    if (ref === deskRefs[bit]) return;
    fitState();
    let changed = false;
    if (deskRefs[bit] && mark(deskRefs[bit], bit, false)) changed = true;
    if (ref && mark(ref, bit, true)) changed = true;
    deskRefs[bit] = ref;
    if (changed) redraw();
  }

  // The tint is drawn from the room's own floor triangles, so a new room is
  // a frame and no upload. The scene calls this again with the same room on
  // every turn of the view, which the matrix already follows.
  function setHoverRoom(room) {
    if ((room?.id ?? null) === (held.hoverRoom?.id ?? null)) return;
    held.hoverRoom = room ?? null;
    redraw();
  }

  // Rewrites the named items' bytes in the kept arrays and queues them for
  // upload. It says false, with the caller to rebuild every item, when an
  // item was removed or added or changed shape: those are single events and
  // an in-place write cannot make room for them.
  function moveItems(byItem) {
    const slot = meshes.furniture;
    const written = new Map();
    for (const key of furniturePending) {
      const blocks = byItem.get(key);
      if (!blocks) return false;
      const vertex = writeItem(slot.mesh, key, blocks, refs);
      const edge = vertex && writeItemEdges(slot.edges, key, blocks, refs);
      if (!edge) return false;
      written.set(key, { vertex, edge });
    }
    // Only now: a failed item above leaves the slot to be rebuilt, which
    // discards whatever was queued for it.
    slot.patches ??= new Map();
    for (const [key, ranges] of written) slot.patches.set(key, ranges);
    return true;
  }

  function sync(frame) {
    // The scene gives the skin before the first frame; a frame without one
    // would be drawn in no colours at all.
    if (!held.palette) throw new Error('no palette');
    if (frame.walls !== wallsSource) {
      wallsSource = frame.walls;
      setMesh('walls', [{ key: null, blocks: frame.walls.solids }]);
      setMesh('leaves', [{ key: null, blocks: frame.walls.leaves }]);
    }
    if (furniturePending !== null && !(furniturePending !== ALL && moveItems(frame.furnitureByItem))) {
      setMesh('furniture', itemGroups(frame.furnitureByItem));
    }
    if (furniturePending !== null) furnitureDrawn = frame.furnitureByItem;
    furniturePending = null;
    fitState();
    if (frame.cutWalls !== lastCut) {
      lastCut = frame.cutWalls;
      setCut(frame.cutWalls);
    }
    // Copied, not kept: the page's state object changes under a tween, and a
    // zoom redraw must show the frame that was drawn, not one half made.
    const { state, view } = frame;
    inputs = {
      view, wallHeight: state.wallHeight, cutHeight: frame.cutHeight, build: state.build,
      enabled: { walls: true, leaves: Boolean(state.doors), furniture: Boolean(state.furniture) },
      glass: Boolean(state.glass),
    };
  }

  // ---- drawing
  function paint() {
    const drawn = { prisms: 0, faces: 0 };
    if (lost || !inputs) return drawn;
    for (const slot of slots) flush(slot);
    if (stateStale !== null) uploadState();

    // Collected before this paint's own query starts. The query starts after
    // the uploads, so it times the drawing alone, and ends however the
    // drawing ends: a query left running would break the next beginQuery.
    gpu?.poll();
    gpu?.begin();
    try {
      drawFrame(drawn);
    } finally {
      gpu?.end();
    }
    pending = false;
    debug.counters.draws += 1;
    return drawn;
  }

  // Everything one paint sends after its uploads: the clear and every draw
  // call, adding what it drew to drawn.
  function drawFrame(drawn) {
    gl.clearColor(0, 0, 0, 0);
    gl.clearDepth(1);
    gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
    gl.activeTexture(gl.TEXTURE1);
    gl.bindTexture(gl.TEXTURE_2D, coloursTexture);
    gl.activeTexture(gl.TEXTURE0);
    gl.bindTexture(gl.TEXTURE_2D, stateTexture);

    const { view } = inputs;
    const matrix = clipMatrix(view, transform, size, depthRange);
    // A program keeps its own uniforms, so each one is given the frame's
    // numbers the first time the frame uses it; the passes switch between
    // the two programs many times and need them only once.
    let current = null;
    const placed = new Set();
    const use = (record) => {
      const { program, uniforms } = record;
      if (current !== record) gl.useProgram(program);
      current = record;
      if (placed.has(record)) return uniforms;
      placed.add(record);
      gl.uniformMatrix4fv(uniforms.uMatrix, false, matrix);
      gl.uniform2f(uniforms.uToViewer, view.toViewer[0], view.toViewer[1]);
      // One screen metre in clip space, read off the matrix's own scale so
      // an offset in screen metres zooms with the picture.
      gl.uniform2f(uniforms.uMetre, (2 * transform.k * PX_PER_M) / size[0], (-2 * transform.k * PX_PER_M) / size[1]);
      gl.uniform2f(uniforms.uScreenOffset, 0, 0);
      gl.uniform1f(uniforms.uWallHeight, inputs.wallHeight);
      gl.uniform1f(uniforms.uCutHeight, inputs.cutHeight);
      gl.uniform1f(uniforms.uBuild, inputs.build);
      gl.uniform1i(uniforms.uState, 0);
      // The page theme's colour, which can change with no change of skin.
      gl.uniform3f(uniforms.uAccent, ...skin.accent);
      if (record === faces) {
        const turn = (view.theta * Math.PI) / 180;
        gl.uniform2f(uniforms.uTurn, Math.cos(turn), Math.sin(turn));
        gl.uniform1i(uniforms.uColours, 1);
        gl.uniform1f(uniforms.uTileWidth, TILE_LINE_WIDTH * ratio);
        gl.uniformMatrix4x2fv(uniforms.uPicture, false, pictureMatrix(view));
        // One device pixel in the picture's units, which is what the
        // hatching's anti-aliasing is measured against.
        gl.uniform1f(uniforms.uHatchPixel, 1 / (transform.k * ratio));
        gl.uniform1f(uniforms.uHatchOnly, debug.only === 'hatch' ? 1 : 0);
      } else {
        gl.uniform2f(uniforms.uViewport, gl.canvas.width, gl.canvas.height);
        gl.uniform1f(uniforms.uPixelRatio, ratio);
      }
      return uniforms;
    };

    // One entry in debug.passes is one draw call.
    const triangles = (slot, { start, count }, name) => {
      if (!count) return false;
      use(faces);
      gl.bindVertexArray(slot.vao);
      gl.drawElements(gl.TRIANGLES, count, gl.UNSIGNED_INT, start * Uint32Array.BYTES_PER_ELEMENT);
      debug.passes.push(name);
      drawn.faces += count / 3;
      return true;
    };
    const lines = (array, count, name, { colour, width, dash = false, accent = false }) => {
      if (!count) return false;
      const uniforms = use(edges);
      gl.uniform4f(uniforms.uEdgeColour, ...colour);
      // In device pixels, so the line is as wide on a dense display as the
      // SVG's stroke; the zoom is in the matrix and never in the width.
      gl.uniform1f(uniforms.uEdgeWidth, width * ratio);
      gl.uniform1f(uniforms.uDash, dash ? 1 : 0);
      gl.uniform1f(uniforms.uAccentOnly, accent ? 1 : 0);
      gl.bindVertexArray(array);
      gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, count);
      debug.passes.push(name);
      return true;
    };

    debug.passes.length = 0;
    debug.counters.edges = 0;
    // A trial that asks for the blocks or the outlines alone gets neither
    // the ground nor the glazing.
    const whole = debug.only === null;

    if (whole) {
      // Every block stands on the ground and the view is never from below,
      // so nothing here can be in front of a block: it is painted first, in
      // the SVG renderer's order, and each part simply covers the last.
      gl.disable(gl.DEPTH_TEST);
      gl.enable(gl.BLEND);
      gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
      const { mesh } = ground;
      if (held.palette.shadowOpacity > 0) {
        const uniforms = use(faces);
        for (const [x, y] of SHADOW_OFFSETS) {
          gl.uniform2f(uniforms.uScreenOffset, x, y);
          triangles(ground, mesh.shadow, 'shadow');
        }
        gl.uniform2f(uniforms.uScreenOffset, 0, 0);
      }
      // The void floors, the slab's sides and its top follow one another in
      // the index list.
      triangles(ground, { start: mesh.voids.start, count: mesh.voids.count + mesh.sides.count + mesh.top.count }, 'ground');
      lines(ground.edgeVao, ground.edges.slab.count, 'ground-edges', skin.edges.slab);
      triangles(ground, mesh.rooms, 'ground');
      lines(ground.partVaos.rooms, ground.edges.rooms.count, 'ground-edges', skin.edges.rooms);
      lines(ground.partVaos.zones, ground.edges.zones.count, 'ground-edges', skin.edges.zones);
      triangles(ground, mesh.patches, 'ground');
      // The highlighted room's tint goes over everything of the floor and
      // under every block, so furniture standing in the room stays legible.
      const tinted = held.hoverRoom ? mesh.roomRanges.get(held.hoverRoom.id) : null;
      if (tinted) {
        const uniforms = use(faces);
        const [x0, y0] = view.project(0, 0, 0);
        const [x1, y1] = view.project(0, 0, ROOM_TINT.height);
        gl.uniform1f(uniforms.uRoomTint, ROOM_TINT.opacity);
        gl.uniform2f(uniforms.uScreenOffset, x1 - x0, y1 - y0);
        triangles(ground, tinted, 'room-tint');
        gl.uniform1f(uniforms.uRoomTint, 0);
        gl.uniform2f(uniforms.uScreenOffset, 0, 0);
      }
      gl.disable(gl.BLEND);
    }

    gl.enable(gl.DEPTH_TEST);
    gl.depthFunc(gl.LEQUAL);
    if (debug.only !== 'edges') {
      // A face and its own outline are at one depth, and which of the two
      // won would vary from pixel to pixel. Pushing every face back by the
      // smallest step the depth buffer can tell apart puts each just behind
      // its outline and leaves the faces' order among themselves alone.
      gl.enable(gl.POLYGON_OFFSET_FILL);
      gl.polygonOffset(1, 1);
      for (const name of BLOCK_PASSES) {
        const slot = meshes[name];
        if (inputs.enabled[name] && triangles(slot, slot.mesh.opaque, name)) drawn.prisms += slot.blocks;
      }
      gl.disable(gl.POLYGON_OFFSET_FILL);
    }
    // A skin without outlines draws none; this rule is for the block
    // outlines only. A highlighted desk has its accent outline on every
    // skin, as its stroke on the SVG has.
    const outlined = (whole || debug.only === 'edges') && held.palette.edgeOpacity > 0;
    const accented = whole && inputs.enabled.furniture
      && Boolean(deskRefs[STATE.DESK_HOVER] || deskRefs[STATE.DESK_SELECTED]);
    if (outlined || accented) {
      // The lines are tested against the faces' depth and leave none of
      // their own: a line's faded border would otherwise hide what is drawn
      // behind it later.
      gl.depthMask(false);
      gl.enable(gl.BLEND);
      gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
      if (debug.only === 'edges') gl.disable(gl.DEPTH_TEST);
      for (const [name, of] of outlined ? EDGE_PASSES : []) {
        const slot = meshes[of];
        // The opaque blocks' records come first; glazing's are drawn with
        // the glazing.
        const count = slot.edges.glass.start;
        if (inputs.enabled[of] && lines(slot.edgeVao, count, name, skin.edges.blocks)) debug.counters.edges += count;
      }
      // Every furniture record is offered and the shader keeps the marked
      // desks': drawn after the block outlines, the accent covers the
      // desk's own.
      if (accented) lines(meshes.furniture.edgeVao, meshes.furniture.edges.glass.start, 'accent-edges', skin.edges.accent);
      gl.disable(gl.BLEND);
      // Clearing the depth buffer needs depth writes on.
      gl.depthMask(true);
    }
    if (whole && inputs.glass) {
      // Glazing is the one thing drawn out of depth order: after everything
      // opaque, so what is behind a pane is already there to show through
      // it, and without writing depth, so one pane does not hide another.
      // Panes blend in buffer order, unsorted.
      gl.depthMask(false);
      gl.enable(gl.BLEND);
      gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
      // Pushed back as the opaque faces are, so a pane that meets a sill or
      // a frame at one depth does not cover the outline drawn there.
      gl.enable(gl.POLYGON_OFFSET_FILL);
      for (const name of BLOCK_PASSES) {
        const slot = meshes[name];
        if (inputs.enabled[name] && triangles(slot, slot.mesh.glass, 'glass')) drawn.prisms += slot.glassBlocks;
      }
      gl.disable(gl.POLYGON_OFFSET_FILL);
      for (const name of BLOCK_PASSES) {
        const slot = meshes[name];
        if (inputs.enabled[name]) lines(slot.partVaos.glass, slot.edges.glass.count, 'glass-edges', skin.edges.glass);
      }
      gl.disable(gl.BLEND);
      gl.depthMask(true);
    }
    gl.bindVertexArray(null);
  }

  // A redraw can be asked for several times a frame and is often followed
  // by a full draw in the same frame (an instant fit, a skin change); it
  // runs only if nothing has painted since.
  function redraw() {
    pending = true;
    requestFrame(() => { if (pending) paint(); });
  }

  function draw(frame) {
    sync(frame);
    return paint();
  }

  function setZoom(next) {
    transform = { k: next.k, x: next.x, y: next.y };
    redraw();
  }

  // A skin change is numbers only: the vertices carry an index into the
  // colour table and the records carry no colour or width at all.
  function setPalette(palette) {
    const rgb = (css) => toRgba(css, parseColour).slice(0, 3);
    const options = { ...(parseColour && { parse: parseColour }), ...(mixColour && { mix: mixColour }) };
    // Worked out before anything is kept, so a palette that lacks a colour
    // throws and leaves the last good skin in place.
    const table = colourTable(palette, rooms, options);
    const floorEdge = rgb(palette.floorEdge);
    const accent = rgb(palette.accent);
    const next = {
      accent,
      shade: [palette.shadeMin, palette.shadeMax],
      tileLine: toRgba(palette.tileLine, parseColour),
      // The pencil is the outline's colour at the hatching's own strength;
      // the outline's opacity is not the pencil's.
      hatch: Boolean(palette.hatch),
      hatchColour: rgb(palette.edge),
      edges: {
        blocks: { colour: [...rgb(palette.edge), palette.edgeOpacity], width: palette.edgeWidth },
        slab: { ...SLAB_EDGE, colour: [...rgb(palette.edge), SLAB_EDGE.opacity] },
        rooms: { ...ROOM_EDGE, colour: [...floorEdge, ROOM_EDGE.opacity] },
        zones: { ...ZONE_EDGE, colour: [...floorEdge, ZONE_EDGE.opacity] },
        glass: { colour: [...rgb(palette.glass), GLASS_EDGE_OPACITY], width: palette.edgeWidth },
        // The shader takes this pass's colour and widths from the accent
        // colour and the state byte; what is given here is not read.
        accent: { colour: [...accent, 1], width: 0, accent: true },
      },
    };
    held.palette = palette;
    debug.palette = palette;
    colours = table;
    skin = next;
    // A lost context is given all of this when it is restored.
    if (!lost) {
      uploadColours();
      sendSkin();
    }
    redraw();
  }

  // width and height are the stage's CSS pixels. Setting a canvas's size
  // clears it, even to the size it has, so an unchanged size is left alone.
  function resize(width, height, dpr) {
    ratio = dpr;
    const [w, h] = canvasSize(width, height, dpr, maxSize);
    if (size[0] === width && size[1] === height && gl.canvas.width === w && gl.canvas.height === h) return;
    size = [width, height];
    gl.canvas.width = w;
    gl.canvas.height = h;
    gl.viewport(0, 0, w, h);
    paint();
  }

  function contextLost() {
    lost = true;
  }

  // The old handles died with the context; using one on the new context is
  // an error, so they are dropped rather than deleted.
  function contextRestored() {
    gpu?.reset();
    lost = false;
    stateTexture = null;
    stateStale = 'all';
    coloursTexture = null;
    for (const slot of slots) {
      slot.vao = slot.vertexBuffer = slot.indexBuffer = slot.edgeVao = slot.edgeBuffer = slot.partVaos = null;
      slot.stale = true;
      slot.patches?.clear();
    }
    createPrograms();
    if (colours) uploadColours();
    gl.viewport(0, 0, gl.canvas.width, gl.canvas.height);
    paint();
  }

  // ---- picking
  const NOTHING = Object.freeze({ itemId: null, deskId: null, roomId: null });

  // What is in front at a point of the window. The floor is drawn in
  // reference numbers into the one-pixel target, from the frame last drawn:
  // the room floors first, which lie under every block and so need no depth
  // test, then the walls, the leaves and the furniture that the frame shows,
  // against the depth buffer. Walls are drawn so that one in front of a room
  // or a desk hides it from the pointer; a wall's own number then answers as
  // nothing. Glazing, outlines, the slab, patches and the shadow are left
  // out: the pointer reaches what is behind glass and never aims at a line.
  function pick(clientX, clientY) {
    if (lost || !inputs) return { ...NOTHING };
    const box = gl.canvas.getBoundingClientRect();
    // The pixel grid of the picture: CSS pixels times the ratio it was
    // sized with, counted from the canvas's corner.
    const width = size[0] * ratio;
    const height = size[1] * ratio;
    const px = Math.floor((clientX - box.left) * ratio);
    const py = Math.floor((clientY - box.top) * ratio);
    if (px < 0 || py < 0 || px >= width || py >= height) return { ...NOTHING };
    // A pick can come before the frame that follows a change (a click
    // straight after a toggle); it must read the floor as it now is.
    for (const slot of slots) flush(slot);
    if (stateStale !== null) uploadState();

    const { view } = inputs;
    const matrix = multiply(pickMatrix(px, py, width, height), clipMatrix(view, transform, size, depthRange));
    const elements = (slot, { start, count }) => {
      if (!count) return;
      gl.bindVertexArray(slot.vao);
      gl.drawElements(gl.TRIANGLES, count, gl.UNSIGNED_INT, start * Uint32Array.BYTES_PER_ELEMENT);
    };
    const [r, g, b] = picker.read(() => {
      const { uniforms } = picks;
      gl.useProgram(picks.program);
      gl.uniformMatrix4fv(uniforms.uMatrix, false, matrix);
      gl.uniform2f(uniforms.uToViewer, view.toViewer[0], view.toViewer[1]);
      gl.uniform1f(uniforms.uWallHeight, inputs.wallHeight);
      gl.uniform1f(uniforms.uCutHeight, inputs.cutHeight);
      gl.uniform1f(uniforms.uBuild, inputs.build);
      gl.uniform1i(uniforms.uState, 0);
      gl.activeTexture(gl.TEXTURE0);
      gl.bindTexture(gl.TEXTURE_2D, stateTexture);
      // A blended number is two numbers averaged, which is a third thing's.
      gl.disable(gl.BLEND);
      gl.disable(gl.DEPTH_TEST);
      elements(ground, ground.mesh.rooms);
      gl.enable(gl.DEPTH_TEST);
      gl.depthFunc(gl.LEQUAL);
      for (const name of BLOCK_PASSES) if (inputs.enabled[name]) elements(meshes[name], meshes[name].mesh.opaque);
      gl.bindVertexArray(null);
    });
    const found = refs.describe(decodeRef(r, g, b));
    if (found?.type === 'item') return { itemId: found.id, deskId: deskOfItem(found.id) ?? null, roomId: null };
    if (found?.type === 'room') return { ...NOTHING, roomId: found.id };
    return { ...NOTHING };
  }

  // ---- test hooks
  // The bytes an item's blocks and outline records take in the furniture
  // buffers, or null for a key with no place there.
  function itemBytes(key) {
    const { mesh, edges: records } = meshes.furniture;
    const vertex = mesh?.ranges.get(key);
    const edge = records?.ranges.get(key);
    return vertex && edge ? { vertex: vertex.vertexCount * VERTEX_BYTES, edge: edge.count * EDGE_BYTES } : null;
  }

  // The two heights each block is drawn between in the frame last drawn, as
  // [block id, wall id or null, bottom, top], for every block of the groups
  // that frame shows; a block the shader hides has no row. A trial has no
  // path per face to read here: a block's outline is its unchanged buffer and
  // these two numbers, worked out by the shader's reference arithmetic from
  // the numbers and the cut bits the shader itself is given.
  function heights() {
    if (!inputs) return [];
    const rows = [];
    const add = (blocks) => {
      for (const block of blocks) {
        if (!inputs.glass && !isOpaque(block)) continue;
        const cut = block.wallId != null && (stateBytes[refs.wall(block.wallId)] & STATE.CUT) !== 0;
        const span = shaderSpan(block, { wallHeight: inputs.wallHeight, cut, cutHeight: inputs.cutHeight, build: inputs.build });
        if (span) rows.push([block.id, block.wallId ?? null, span[0], span[1]]);
      }
    };
    add(wallsSource.solids);
    if (inputs.enabled.leaves) add(wallsSource.leaves);
    if (inputs.enabled.furniture) for (const blocks of furnitureDrawn.values()) add(blocks);
    return rows;
  }

  // The drawing buffer is cleared once the browser has shown it, so each of
  // these draws before it reads.
  function coverage() {
    paint();
    const { width, height } = gl.canvas;
    const pixels = new Uint8Array(width * height * 4);
    gl.readPixels(0, 0, width, height, gl.RGBA, gl.UNSIGNED_BYTE, pixels);
    let covered = 0;
    for (let i = 3; i < pixels.length; i += 4) if (pixels[i] !== 0) covered++;
    return covered / (width * height);
  }

  function pixel(clientX, clientY) {
    paint();
    const box = gl.canvas.getBoundingClientRect();
    const x = Math.floor(((clientX - box.left) * gl.canvas.width) / box.width);
    // The drawing buffer's rows run upwards and the page's downwards.
    const y = gl.canvas.height - 1 - Math.floor(((clientY - box.top) * gl.canvas.height) / box.height);
    const out = new Uint8Array(4);
    gl.readPixels(x, y, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, out);
    return [...out];
  }

  function clientPoint(x, y, z = 0) {
    if (!inputs) return null;
    const m = clipMatrix(inputs.view, transform, size, depthRange);
    const box = gl.canvas.getBoundingClientRect();
    const cx = m[0] * x + m[4] * y + m[8] * z + m[12];
    const cy = m[1] * x + m[5] * y + m[9] * z + m[13];
    return [box.left + ((cx + 1) / 2) * box.width, box.top + ((1 - cy) / 2) * box.height];
  }

  function destroy() {
    for (const slot of slots) {
      gl.deleteVertexArray(slot.vao ?? null);
      gl.deleteBuffer(slot.vertexBuffer ?? null);
      gl.deleteBuffer(slot.indexBuffer ?? null);
      gl.deleteVertexArray(slot.edgeVao ?? null);
      for (const array of Object.values(slot.partVaos ?? {})) gl.deleteVertexArray(array);
      gl.deleteBuffer(slot.edgeBuffer ?? null);
    }
    gl.deleteTexture(stateTexture);
    gl.deleteTexture(coloursTexture);
    gl.deleteProgram(faces.program);
    gl.deleteProgram(edges.program);
    gl.deleteProgram(picks.program);
    picker.destroy();
    gpu?.destroy();
    // Nothing may draw after this; a redraw already asked for finds no frame.
    inputs = null;
  }

  createPrograms();

  return {
    wallBuildHeight: WALL_BUILD_HEIGHT,
    // Fixed at creation: whether the browser offers timer queries does not
    // change while the context lives.
    get gpuTimed() { return gpu !== null; },
    draw, setZoom, resize, setPalette,
    // changed is a Set of item keys, or undefined when any may have changed.
    furnitureChanged(changed) {
      if (furniturePending === ALL) return;
      if (changed === undefined || changed === null) {
        furniturePending = ALL;
        return;
      }
      furniturePending ??= new Set();
      for (const key of changed) furniturePending.add(key);
    },
    setEditSelection,
    setDeskSelection(id) { setDesk(STATE.DESK_SELECTED, id); },
    setDeskHover(id) { setDesk(STATE.DESK_HOVER, id); },
    setRoomSelection(room) { held.roomSelection = room; },
    setHoverRoom,
    pick,
    contextLost, contextRestored,
    debug,
    destroy,
  };
}

// mountGlRenderer is the renderer factory the scene calls: it puts a canvas
// under the stage, keeps it the stage's size, and hands the context to
// createGlRenderer. root is the scene's viewport group, which still holds
// the overlay, outlines and labels and so still follows the zoom.
// onGpu(ms) is given the graphics card's time for each paint while
// gpuActive() is true; see gpu-timer.js.
export function mountGlRenderer({ svg, root, plan, footprint, rooms, hooks, itemOfDesk, deskOfItem, onGpu, gpuActive }) {
  const svgEl = svg.node();
  const view = svgEl.ownerDocument.defaultView;
  const canvas = svgEl.ownerDocument.createElement('canvas');
  canvas.className = 'stage-gl';
  canvas.setAttribute('aria-hidden', 'true');
  const gl = canvas.getContext('webgl2', { alpha: true, premultipliedAlpha: true, antialias: true, depth: true });
  if (!gl) throw new Error('WebGL2 is not available');

  // Everything attached so far, newest last. A start that fails part way
  // takes back exactly that much before it throws, so whoever asked can draw
  // the floor another way on a page with nothing left over; destroy() takes
  // back all of it.
  const attached = [];
  const detach = () => { while (attached.length) attached.pop()(); };
  // A page may hold only a few contexts and a floor load makes a new one;
  // giving this one up now does not wait for garbage collection.
  attached.push(() => gl.getExtension('WEBGL_lose_context')?.loseContext());

  let waiting = 0;
  const requestFrame = (callback) => {
    if (waiting) return;
    waiting = view.requestAnimationFrame(() => { waiting = 0; callback(); });
  };
  let core = null;
  try {
    // Made before the canvas joins the page: if the shaders do not build,
    // nothing of it was ever there.
    core = createGlRenderer({
      gl, plan, refs: createRefs(plan), hooks, requestFrame, footprint, rooms, itemOfDesk, deskOfItem,
      gpu: createGpuTimer(gl, { onGpu, active: gpuActive }),
    });
    attached.push(() => core.destroy());
    attached.push(() => { if (waiting) view.cancelAnimationFrame(waiting); });
    svgEl.before(canvas);
    attached.push(() => canvas.remove());

    // The stage's box in CSS pixels, fractions and all: the matrix must use
    // the width the browser stretches the canvas to, or the picture drifts
    // from the SVG towards the far edge. A hidden stage has no box; the
    // canvas is hidden with it and keeps its size for when it returns.
    const measure = () => {
      const { width, height } = svgEl.getBoundingClientRect();
      if (width > 0 && height > 0) core.resize(width, height, view.devicePixelRatio);
    };
    const observer = new view.ResizeObserver(measure);
    attached.push(() => observer.disconnect());
    observer.observe(svgEl);
    // The first frame is drawn before the observer first reports.
    measure();

    // A window moved to a display of another density changes the pixel ratio
    // and not the stage's size, which the observer does not see. A resolution
    // query matches one ratio only, so it is asked again at each new one.
    let ratio = null;
    const onRatio = () => { measure(); watchRatio(); };
    function watchRatio() {
      ratio = view.matchMedia(`(resolution: ${view.devicePixelRatio}dppx)`);
      ratio.addEventListener('change', onRatio, { once: true });
    }
    watchRatio();
    attached.push(() => ratio.removeEventListener('change', onRatio));

    // Without preventDefault the browser never restores the context.
    const onLost = (event) => { event.preventDefault(); core.contextLost(); };
    const onRestored = () => core.contextRestored();
    canvas.addEventListener('webglcontextlost', onLost);
    canvas.addEventListener('webglcontextrestored', onRestored);
    attached.push(() => {
      canvas.removeEventListener('webglcontextlost', onLost);
      canvas.removeEventListener('webglcontextrestored', onRestored);
    });
  } catch (err) {
    detach();
    throw err;
  }

  return {
    ...core,
    // The overlay and labels are in the viewport group and --zoom-k keeps
    // the labels' size; both are written on every call because the canvas is
    // redrawn on every call, and the two must not part during a gesture.
    setZoom(transform) {
      root.attr('transform', transform);
      root.style('--zoom-k', transform.k);
      core.setZoom(transform);
    },
    destroy: detach,
  };
}
