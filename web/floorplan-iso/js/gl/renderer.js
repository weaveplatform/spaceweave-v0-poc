// The WebGL2 renderer: blocks are sent to the graphics card once, and each
// frame sends only numbers. The view angle, pan and zoom are one matrix; wall
// height, cut height and build progress are uniforms; which walls are cut is
// a small texture; the doors and furniture toggles choose which ranges are
// drawn. Depth comes from the depth buffer, so nothing is sorted. Outlines
// are a second program over one record per edge, drawn after the faces.
//
// createGlRenderer needs a WebGL2 context and no DOM, so Node tests drive it
// with a recording stand-in. mountGlRenderer is the part that touches the
// page.

import { EDGE_BYTES, EDGE_LAYOUT, VERTEX_BYTES, VERTEX_LAYOUT, blockMesh, createRefs, edgeRecords } from './buffers.js';
import { toRgba } from './colours.js';
import { canvasSize, clipMatrix, depthRangeOf } from './matrix.js';
import {
  EDGE_ATTRIBUTES, EDGE_FRAGMENT, EDGE_VERTEX, FACE_ATTRIBUTES, FACE_FRAGMENT, FACE_VERTEX, STATE, STATE_WIDTH,
} from './shaders.js';
import { WALL_BUILD_HEIGHT } from './span.js';

// The passes that draw blocks, in drawing order. Later passes are added
// around them under other names; debug.only = 'blocks' keeps just these.
const BLOCK_PASSES = ['walls', 'leaves', 'furniture'];
// The outline passes and the block pass each takes its records and its
// toggle from; debug.only = 'edges' keeps just these.
const EDGE_PASSES = [['wall-edges', 'walls'], ['leaf-edges', 'leaves'], ['furniture-edges', 'furniture']];

// What every program that places blocks is given each frame.
const PLACING = ['uMatrix', 'uToViewer', 'uWallHeight', 'uCutHeight', 'uBuild', 'uState'];
const FACE_UNIFORMS = [...PLACING, 'uTurn'];
const EDGE_UNIFORMS = [...PLACING, 'uViewport', 'uEdgeWidth', 'uEdgeColour'];

const isOpaque = (block) => block.mat !== 'glass';

// Furniture arrives as one flat array in item order; an item's blocks are
// the consecutive ones that carry its id.
function itemGroups(blocks) {
  const groups = [];
  let group = null;
  for (const block of blocks) {
    if (!group || group.key !== block.itemId) {
      group = { key: block.itemId, blocks: [] };
      groups.push(group);
    }
    group.blocks.push(block);
  }
  return groups;
}

// hooks is how picking will report to the scene; nothing is picked yet, so
// it is accepted and not used. parseColour reads a skin's CSS colour; left
// out, it is the page's own parser, which Node does not have.
export function createGlRenderer({ gl, plan, refs, hooks, requestFrame, parseColour }) {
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
  const meshes = Object.fromEntries(BLOCK_PASSES.map((name) => [name, { mesh: null, blocks: 0, stale: true }]));
  let stateBytes = new Uint8Array(STATE_WIDTH);
  // 'all' sends the whole texture again (new, grown or restored); a number is
  // how many rows from the top hold a changed byte; null is up to date.
  let stateStale = 'all';
  let cutRefs = [];
  let lastCut;
  let wallsSource = null;
  let furnitureSource = null;
  let furnitureStale = true;

  let inputs = null;
  let transform = { k: 1, x: 0, y: 0 };
  let size = [1, 1];
  let ratio = 1;
  // A redraw has been asked for and no paint has happened since.
  let pending = false;
  let lost = false;
  // What the setters were last given. Only the palette is read yet: the
  // selections and the hover tint are drawn by later passes, and holding
  // them now means the renderer already answers to the whole interface.
  const held = { palette: null, editSelection: null, deskSelection: null, roomSelection: null, hoverRoom: null };
  // Kept as numbers because a restored context has forgotten its uniforms.
  let edgeColour = [0, 0, 0, 0];

  const debug = {
    counters: { draws: 0, geometryUploads: 0, geometryBytes: 0, stateUploads: 0, edges: 0 },
    passes: [],
    // null, 'blocks' or 'edges'. 'edges' also drops the depth test, so a
    // trial reads the lines alone, with none hidden behind a face that is
    // not drawn.
    only: null,
    coverage,
    pixel,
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
  let stateTexture = null;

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

  function sendEdgeColour() {
    gl.useProgram(edges.program);
    gl.uniform4f(edges.uniforms.uEdgeColour, ...edgeColour);
  }

  function createPrograms() {
    faces = createProgram('block', FACE_VERTEX, FACE_FRAGMENT, FACE_UNIFORMS);
    edges = createProgram('outline', EDGE_VERTEX, EDGE_FRAGMENT, EDGE_UNIFORMS);
    sendEdgeColour();
  }

  // Points the bound vertex array's attributes into the bound buffer.
  function point(attributes, stride, layout) {
    attributes.forEach(([name, , count, type, reading], location) => {
      gl.enableVertexAttribArray(location);
      if (reading === 'integer') gl.vertexAttribIPointer(location, count, gl[type], stride, layout[name]);
      else gl.vertexAttribPointer(location, count, gl[type], reading === 'normalised', stride, layout[name]);
    });
  }

  function upload(slot) {
    const { mesh } = slot;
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
    gl.bindVertexArray(slot.edgeVao);
    gl.bindBuffer(gl.ARRAY_BUFFER, slot.edgeBuffer);
    gl.bufferData(gl.ARRAY_BUFFER, slot.edges.records, gl.STATIC_DRAW);
    point(EDGE_ATTRIBUTES, EDGE_BYTES, EDGE_LAYOUT);
    // One record per edge, not per corner of its quad.
    EDGE_ATTRIBUTES.forEach((_, location) => gl.vertexAttribDivisor(location, 1));
    gl.bindVertexArray(null);
    slot.stale = false;
    debug.counters.geometryUploads += 1;
    debug.counters.geometryBytes += mesh.vertices.byteLength + mesh.indices.byteLength + slot.edges.records.byteLength;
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
    // Glazing is not drawn yet, so it is not counted as drawn either.
    slot.blocks = groups.reduce((n, group) => n + group.blocks.filter(isOpaque).length, 0);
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

  function sync(frame) {
    if (frame.walls !== wallsSource) {
      wallsSource = frame.walls;
      setMesh('walls', [{ key: null, blocks: frame.walls.solids }]);
      setMesh('leaves', [{ key: null, blocks: frame.walls.leaves }]);
    }
    if (furnitureStale || frame.furniture !== furnitureSource) {
      furnitureSource = frame.furniture;
      furnitureStale = false;
      setMesh('furniture', itemGroups(frame.furniture));
    }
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
    };
  }

  // ---- drawing
  function paint() {
    const drawn = { prisms: 0, faces: 0 };
    if (lost || !inputs) return drawn;
    for (const slot of Object.values(meshes)) if (slot.stale) upload(slot);
    if (stateStale !== null) uploadState();

    gl.clearColor(0, 0, 0, 0);
    gl.clearDepth(1);
    gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
    gl.enable(gl.DEPTH_TEST);
    gl.depthFunc(gl.LEQUAL);
    gl.activeTexture(gl.TEXTURE0);
    gl.bindTexture(gl.TEXTURE_2D, stateTexture);

    const { view } = inputs;
    const matrix = clipMatrix(view, transform, size, depthRange);
    // A program keeps its own uniforms, so each one that places blocks is
    // given the frame's numbers again.
    const use = ({ program, uniforms }) => {
      gl.useProgram(program);
      gl.uniformMatrix4fv(uniforms.uMatrix, false, matrix);
      gl.uniform2f(uniforms.uToViewer, view.toViewer[0], view.toViewer[1]);
      gl.uniform1f(uniforms.uWallHeight, inputs.wallHeight);
      gl.uniform1f(uniforms.uCutHeight, inputs.cutHeight);
      gl.uniform1f(uniforms.uBuild, inputs.build);
      gl.uniform1i(uniforms.uState, 0);
      return uniforms;
    };

    debug.passes.length = 0;
    debug.counters.edges = 0;
    if (debug.only !== 'edges') {
      const turn = (view.theta * Math.PI) / 180;
      gl.uniform2f(use(faces).uTurn, Math.cos(turn), Math.sin(turn));
      // A face and its own outline are at one depth, and which of the two
      // won would vary from pixel to pixel. Pushing every face back by the
      // smallest step the depth buffer can tell apart puts each just behind
      // its outline and leaves the faces' order among themselves alone.
      gl.enable(gl.POLYGON_OFFSET_FILL);
      gl.polygonOffset(1, 1);
      for (const name of BLOCK_PASSES) {
        const slot = meshes[name];
        const { start, count } = slot.mesh.opaque;
        if (!inputs.enabled[name] || !count) continue;
        gl.bindVertexArray(slot.vao);
        gl.drawElements(gl.TRIANGLES, count, gl.UNSIGNED_INT, start * Uint32Array.BYTES_PER_ELEMENT);
        debug.passes.push(name);
        drawn.prisms += slot.blocks;
        drawn.faces += count / 3;
      }
      gl.disable(gl.POLYGON_OFFSET_FILL);
    }
    // A skin without outlines, or a renderer not yet given a skin, draws
    // none; this rule is for the block outlines only.
    if (debug.only !== 'blocks' && held.palette?.edgeOpacity > 0) {
      const uniforms = use(edges);
      gl.uniform2f(uniforms.uViewport, gl.canvas.width, gl.canvas.height);
      // In device pixels, so the line is as wide on a dense display as the
      // SVG's stroke; the zoom is in the matrix and never in the width.
      gl.uniform1f(uniforms.uEdgeWidth, held.palette.edgeWidth * ratio);
      // The lines are tested against the faces' depth and leave none of
      // their own: a line's faded border would otherwise hide what is drawn
      // behind it later.
      gl.depthMask(false);
      gl.enable(gl.BLEND);
      gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
      if (debug.only === 'edges') gl.disable(gl.DEPTH_TEST);
      for (const [name, of] of EDGE_PASSES) {
        const slot = meshes[of];
        // The opaque blocks' records come first; glazing's wait for the
        // pass that draws glazing.
        const count = slot.edges.glass.start;
        if (!inputs.enabled[of] || !count) continue;
        gl.bindVertexArray(slot.edgeVao);
        gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, count);
        debug.passes.push(name);
        debug.counters.edges += count;
      }
      gl.disable(gl.BLEND);
      // Clearing the depth buffer needs depth writes on.
      gl.depthMask(true);
    }
    gl.bindVertexArray(null);
    pending = false;
    debug.counters.draws += 1;
    return drawn;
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

  // A skin change is numbers only: the records carry no colour or width.
  function setPalette(palette) {
    held.palette = palette;
    edgeColour = [...toRgba(palette.edge, parseColour).slice(0, 3), palette.edgeOpacity];
    if (!lost) sendEdgeColour();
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
    lost = false;
    stateTexture = null;
    stateStale = 'all';
    for (const slot of Object.values(meshes)) {
      slot.vao = slot.vertexBuffer = slot.indexBuffer = slot.edgeVao = slot.edgeBuffer = null;
      slot.stale = true;
    }
    createPrograms();
    gl.viewport(0, 0, gl.canvas.width, gl.canvas.height);
    paint();
  }

  // ---- test hooks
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
    for (const slot of Object.values(meshes)) {
      gl.deleteVertexArray(slot.vao ?? null);
      gl.deleteBuffer(slot.vertexBuffer ?? null);
      gl.deleteBuffer(slot.indexBuffer ?? null);
      gl.deleteVertexArray(slot.edgeVao ?? null);
      gl.deleteBuffer(slot.edgeBuffer ?? null);
    }
    gl.deleteTexture(stateTexture);
    gl.deleteProgram(faces.program);
    gl.deleteProgram(edges.program);
    // Nothing may draw after this; a redraw already asked for finds no frame.
    inputs = null;
  }

  createPrograms();

  return {
    wallBuildHeight: WALL_BUILD_HEIGHT,
    draw, setZoom, resize, setPalette,
    furnitureChanged() { furnitureStale = true; },
    setEditSelection(ids) { held.editSelection = ids; },
    setDeskSelection(id) { held.deskSelection = id; },
    setRoomSelection(room) { held.roomSelection = room; },
    setHoverRoom(room) { held.hoverRoom = room; },
    pick: () => ({ itemId: null, deskId: null, roomId: null }),
    contextLost, contextRestored,
    debug,
    destroy,
  };
}

// mountGlRenderer is the renderer factory the scene calls: it puts a canvas
// under the stage, keeps it the stage's size, and hands the context to
// createGlRenderer. root is the scene's viewport group, which still holds
// the overlay, outlines and labels and so still follows the zoom.
export function mountGlRenderer({ svg, root, plan, hooks }) {
  const svgEl = svg.node();
  const view = svgEl.ownerDocument.defaultView;
  const canvas = svgEl.ownerDocument.createElement('canvas');
  canvas.className = 'stage-gl';
  canvas.setAttribute('aria-hidden', 'true');
  const gl = canvas.getContext('webgl2', { alpha: true, premultipliedAlpha: true, antialias: true, depth: true });
  if (!gl) throw new Error('WebGL2 is not available');

  let waiting = 0;
  const requestFrame = (callback) => {
    if (waiting) return;
    waiting = view.requestAnimationFrame(() => { waiting = 0; callback(); });
  };
  // Made before the canvas joins the page: if the shaders do not build, this
  // throws and the page is as it was.
  const core = createGlRenderer({ gl, plan, refs: createRefs(plan), hooks, requestFrame });
  svgEl.before(canvas);

  // The stage's box in CSS pixels, fractions and all: the matrix must use
  // the width the browser stretches the canvas to, or the picture drifts
  // from the SVG towards the far edge. A hidden stage has no box; the canvas
  // is hidden with it and keeps its size for when it returns.
  const measure = () => {
    const { width, height } = svgEl.getBoundingClientRect();
    if (width > 0 && height > 0) core.resize(width, height, view.devicePixelRatio);
  };
  const observer = new view.ResizeObserver(measure);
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

  // Without preventDefault the browser never restores the context.
  const onLost = (event) => { event.preventDefault(); core.contextLost(); };
  const onRestored = () => core.contextRestored();
  canvas.addEventListener('webglcontextlost', onLost);
  canvas.addEventListener('webglcontextrestored', onRestored);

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
    destroy() {
      observer.disconnect();
      ratio.removeEventListener('change', onRatio);
      canvas.removeEventListener('webglcontextlost', onLost);
      canvas.removeEventListener('webglcontextrestored', onRestored);
      if (waiting) view.cancelAnimationFrame(waiting);
      core.destroy();
      // A page may hold only a few contexts and a floor load makes a new
      // one; giving this one up now does not wait for garbage collection.
      gl.getExtension('WEBGL_lose_context')?.loseContext();
      canvas.remove();
    },
  };
}
