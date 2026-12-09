# Spaceweave floor plan workspace

The Go backend for this workspace is the Floorplans module under
`internal/floorplans`, following the selected
[modular-monolith layout](../../docs/adr/0009-use-a-domain-first-modular-monolith.md).
The viewer remains native JavaScript/D3 with no build step.

A static viewer and review workspace for floor plans traced into interactive
3D models. Imported floors appear in the header; four hand-traced examples
and one generated large floor are available separately under **Examples**. `?plan=` links directly to a floor.

| Plan | Source | Size | Calibration |
|---|---|---|---|
| Office | [RoomSketcher office sample](https://wpmedia.roomsketcher.com/content/uploads/2021/12/09160214/RoomSketcher-Office-Floor-Plan-PID3529710-2D-bw-with-Labels.jpg) | 19.3 × 10.7 m | Dimension chains, 34.3 px/m |
| Clinic | [SmartDraw physical therapy office](https://www.smartdraw.com/office-floor-plan/img/medical-office-layout.png) | 46.3 × 28 m | No dimensions; door leaves, treadmills and exam tables, 45 px/m |
| Suites | [New Urban Suites, third floor](https://i.pinimg.com/originals/45/48/50/4548508ef40e615e64ad3b9b6535654b.png) | 19.3 × 28.3 m | Graphic scale bar, 92.27 px/m |
| Corporate | [Corporate office test-fit](https://images.squarespace-cdn.com/content/v1/52f9dfd4e4b067fa9e2bb2cb/1394745812848-0EXC0B4JMUTENEE479E1/Picture3.jpg?format=2500w) | 54.8 × 29.2 m | Room-size labels, 38.6 px/m across and 44 px/m down |

The images are linked, not copied, because they belong to their publishers.
Each plan module's header comment records how its scale was measured.

**Large floor** is not traced from anything: `js/plans/large-floor.js`
generates it. It has about 1,400 walls and 800 furniture items, exists to
measure rendering, and opens with `?plan=large-floor`.

New plans don't need tracing by hand: drop an image on the page (or into a
folder) and the `spaceweave` worker traces it and adds it to the floor selector
for review. See [Adding plans automatically](#adding-plans-automatically).

The frontend has no build step and no npm dependencies. D3 7.9.0 loads
from jsDelivr, pinned with a subresource-integrity hash.

## Run it

```sh
cd web/floorplan-iso
python3 tools/serve.py           # then open http://localhost:8000 (no-cache dev server)
node --test 'test/*.test.js'     # projection, geometry, every plan's invariants, skin tokens
```

## Adding plans automatically

`spaceweave serve` serves this site with the versioned product API and runs the
tracer alongside it:

```sh
# from the repository root; no API key needed
go run ./cmd/spaceweave serve         # then open http://127.0.0.1:8000
```

Use **Import plan** to choose drawings, drop files or paste an image into the
import dialog. Processing appears in **Review**, through
**Uploaded → Queued → Tracing → Review** (drawings also have a **Converting** step).
A ready floor is marked **Needs review**. Review it against **Trace overlay**
and **Source**, then:

- **Approve floor** marks the trace approved.
- **Retrace** uses the current source files and saved layer roles. The automatic
  tracer produces the same result for unchanged inputs.
- **Request changes…** appears only with the Claude tracer, which can use the note.
- **Retry** appears on a failed processing job.

Checks and warnings are visible in Review. Confidence and raw reports are kept
under **Technical details**; tracer confidence is not a measured accuracy score.

**Layer roles** stages edits per floor. Switching floors preserves those drafts
in this page; leaving the page with unsaved edits prompts before discarding them.
Choose a profile name and use **Apply and retrace** to save every staged role in
one request and queue one trace. A failed save retains the edits. If saving
succeeds but queuing fails, **Retry retrace** queues the saved roles without
saving twice. **Discard changes** returns to the reported roles. A completed retrace refreshes the active
model. Source files and space-plan attachments are also managed in Review.

The server answers only to `localhost`-style host names, and the API refuses
requests that don't come from the page itself, because any page open in the
browser can reach a local server. To reach it from another machine, listen on that interface and name
it: `--addr 0.0.0.0:8000 --allow-host my-laptop.local`.

The browser uses `/api/v1` for imported floors, models, reports, attachments and
evidence. Listing follows all pages; a model's source URL points to its versioned
artifact. `/operator/v1/runtime` is a separate installation-only surface and is
not used for floorplan approval or review.

Under `tools/serve.py`, examples, watched generated floors and source comparison
remain viewable, while import, approval and profile writes are unavailable.
Static-file mode is entered only when `/api/v1/info` is absent with a bare/HTML
404. Problem responses, permission refusals, network failures and server errors
do not trigger generated-file fallback.

Every route and generated file needs a signed-in session or a token, unless
an administrator has allowed anonymous viewing (see
[Sign-in, roles and tokens](../../docs/identity.md)). Remote consumers use the [SDK or REST CLI](../../docs/rest-apis.md), rather
than reading the output directory. The Docker image includes Node 22 for the
shared plan validator.

### Drawings

These formats are accepted:

| Format | Notes |
|---|---|
| PNG, JPEG, WebP | Traced as they are |
| DXF | ASCII or binary, any AutoCAD version |
| DWG | AutoCAD 2000, 2004, 2010, 2013 and 2018 formats |
| SVG | Exported from CAD or illustration tools |

The page checks each file before uploading it. The extension has to be one of
these, and the first bytes have to agree with it, so a renamed file or a format
we don't read is refused with a reason and costs nothing. The server checks
again. Common near-misses get specific advice:

- **DWG in another format** (AutoCAD 2007, or Release 14 and older): the
  refusal names the release; save it as DWG 2018 or 2013, or as DXF.
- **PDF**: export the page as PNG, or the drawing as DXF, DWG or SVG.
- **DWF**: export the drawing as DWG or DXF.
- **TIFF, GIF, BMP**: export as PNG.
- **HEIC**: export as JPEG.

PDF support is in progress.

A drawing is rendered to an image here, in Go, before it is traced. Nothing is
sent anywhere for this step. The rendering is black ink on white at up to
4096 px on the long side. Layer colours are dropped so a yellow or cyan layer
doesn't vanish when the tracer thresholds the image. A stray entity far from
the plan is left out of the picture.

**Scale from the drawing.** When a DXF or DWG states its units (`$INSUNITS`), the
rendering's scale is exact. The tracer is told it and holds every submission to
it, so there's no calibrating from dimension strings. When one doesn't state
its units, they're guessed from the drawing's size, and the tracer checks the
guess against a door or a dimension. An SVG measured in millimetres has a paper
scale only, so the tracer calibrates it as usual.

`spaceweave convert` runs the same conversion on its own, which is handy for
seeing what the tracer will see:

```sh
go run ./cmd/spaceweave convert office.dxf              # writes office.png and office.svg
go run ./cmd/spaceweave convert office.dwg              # the same, from a DWG
go run ./cmd/spaceweave convert plan.svg -o plan.png --max-px 2048
```

It prints the size, the scale, and anything it couldn't draw.

### Without the page

`spaceweave watch` runs the same tracer on `floorplans/inbox/` (which `serve`
watches too). Each image copied there is traced and listed in
`generated/catalog.json`; the site polls that file, so the plan appears in the
picker within seconds of the worker finishing. Both folders are git-ignored.

```sh
go run ./cmd/spaceweave watch                       # terminal 1
cd web/floorplan-iso && python3 tools/serve.py      # terminal 2
cp ~/Downloads/some-plan.png floorplans/inbox/      # terminal 3
```

### How plans are traced

By default (`tracer: auto`) plans are traced on the machine running
`spaceweave`, with no model and no API key, and the same file always gives the
same `plan.json`:

- **A DXF or DWG is read as CAD entities.** Layers are recognised by AIA/NCS
  names (`A-WALL`, `A-DOOR`, `A-GLAZ`, …), Uniclass 2015 codes (`EF_25_10`
  walls, `EF_25_30` doors and windows, `Ss_40_15` furniture, …) and common
  words (`WALL`, `MUR`, …), or every layer when none is named. Walls are pairs
  or bundles of parallel lines and polylines; long runs on window layers are
  curtain walling; circles on structural layers are columns. Doors are swing
  arcs (in blocks or loose, including elliptical ones), which give the hinge
  and swing; room names are the room-name text inside each room, not desk or
  room numbers; furniture blocks are matched to the site's furniture by name.
  The scale is exact when the drawing states its units, and areas written on
  the drawing ("23.3 sf", "12 m²") overrule units that contradict them. A
  space-planning drawing with room outlines but no walls is read as an area
  plan, its outlines becoming the walls.
- **An image is read from its pixels.** Walls are the thick strokes, found
  with a distance transform and traced as horizontal and vertical bands.
  Gaps between collinear walls become doors (when a swing arc is drawn),
  windows (thin lines across) or plain openings. The scale comes from the
  drawing when the image was rendered from one, and otherwise from door
  widths (taken as 0.86 m), marked as assumed; with enough doors each axis is
  measured on its own, which catches a squashed image. Walls drawn as two
  faces or hatched are filled in first; slanted walls are read by turning the
  image to their angle; thin partitions count as walls when both ends meet a
  wall.
- **Both** go through the same core: walls are snapped, joined at corners and
  T-junctions, and split into a planar graph; its faces are the rooms; walls
  on the outer face are exterior; rooms are named, zoned and floored from
  their labels, and a room of 100 m² or more is published as an open-plan
  zone unless its name makes it a meeting room. The result passes the same checks as a hand trace (the site's
  validator, `tools/validate.mjs`) before it is published, with a confidence
  computed from the evidence and caveats saying what was guessed.

Accuracy on plan images drawn from the four hand traces (`make eval`, which
also scores each plan drawn thin, bold, scanned, outlined and hatched). Walls
count within 3 px; a room counts when a traced room, or a group of them,
covers it at 90% overlap; doors found also have the right swing and hinge:

| Plan (clean drawing) | Wall recall / precision | Rooms | Openings | Scale error |
|---|---|---|---|---|
| Office | 1.00 / 0.96 | 13 of 13 | 22 of 22 | −1.7% (assumed from doors) |
| Clinic | 1.00 / 0.97 | 36 of 36 | 53 of 53 | −1.8% |
| Suites | 0.97 / 0.86 | 32 of 36 | 49 of 53 | +0.8% |
| Corporate | 0.84 / 0.85 | 25 of 58 | 74 of 95 | +11% |

What the image reader doesn't do yet: room names (images get "Room N" until
OCR lands), lift shafts and risers drawn as free-standing thin boxes, curved
walls, and windows inside walls drawn as outlines (they get filled in).

With `tracer: claude`, a Claude agent traces instead, the way the hand
tracing was done: it views crops with pixel rulers, measures wall faces, and
submits traces until the validator and the overlay are both clean. **Images
are then sent to the Claude API** (Anthropic), so don't drop in anything you
aren't allowed to share with a third-party service, and set
`ANTHROPIC_API_KEY` (or sign in with `ant auth login`).

The review buttons have command-line equivalents:

```sh
go run ./cmd/spaceweave plans list
go run ./cmd/spaceweave plans approve <id>                  # drops the Draft badge
go run ./cmd/spaceweave plans reject <id> --note "The kitchen is missing"
go run ./cmd/spaceweave plans retry <id>                    # re-run a failed plan
go run ./cmd/spaceweave trace plan.png                      # one file, no watcher
```

A rejected plan goes back in the queue. With `tracer: claude` the next run
gets the note and the rejected trace, and corrects that trace rather than
starting over.

Each `generated/<id>/` folder holds these files:

| File | Contents |
|---|---|
| `source.<ext>` | The uploaded image, or the PNG rendered from a drawing |
| `original.<ext>` | An uploaded drawing, as it was sent |
| `drawing.svg` | A drawing rendered as SVG in its layer colours, linked from Review's technical details |
| `plan.json` | The plan in metres, in the same shape as a `js/plans/*.js` module |
| `trace.json` | The trace, in source pixels |
| `overlay.png` | The trace drawn over the image |
| `report.json` | The tracer, confidence, caveats, calibration evidence, remaining problems, and (Claude only) tokens and cost |
| `transcript.jsonl` | Claude only: one line per agent turn, with its text, tool calls and the results (no images) |

**Cost.** The automatic tracer costs nothing. With `tracer: claude` a trace
runs on Claude Opus 5.5 at high effort. Expect a few dollars
for a simple plan and up to about $15 for a dense floor. Each run stops at
whichever limit it hits first:

- `limits.maxUsd`, $15 by default, worked out from token usage and `prices`;
- 120 turns;
- 12 submissions;
- 45 minutes.

If the run already has a valid trace when it stops, that trace is still
published, with the reason in its caveats. Otherwise the plan is marked failed.

**Configuration.** Settings come from the defaults, then `spaceweave.yaml`, then
`SPACEWEAVE_*` environment variables, then flags. Later sources override earlier
ones. [`spaceweave.example.yaml`](../../spaceweave.example.yaml) lists every key.
Unknown keys are rejected, so a misspelt limit can't be silently ignored.
`tracer` is `auto` (the default) or `claude`; the model, effort, limits and
prices apply only to `claude`. The API key is never a setting: the Anthropic SDK reads `ANTHROPIC_API_KEY` or an
`ant auth login` profile. Node must be on the `PATH`, because every submission
runs `tools/validate.mjs`.

## Workspace controls

**View** keeps the model, selection and viewing controls together. **Review**
contains source comparison, warnings, approval, processing, source files and
layer roles. **Import plan** opens a separate dialog. Appearance and camera help
are collapsed until needed.

- Switch between **3D**, **Bird's-eye** and **Plan**, or rotate in 90° steps.
- Hover a room or desk to highlight it; click to select it. The selection panel
  shows its source name and area or dimensions. A room can also be selected
  from the room picker. Selection alone does not move the camera or change cuts.
- **Focus** zooms to the selected object and identifies its room for cutaways.
  Enabled cutaways switch to **Reveal focused room**; **Off** stays off.
  **Clear** and Escape clear selection, preserving the room focus.
- **Fit** fits the whole model without changing the cutaway target. **Whole
  floor** clears room focus and returns room cutaways to the exterior policy.
- The **Walls** section groups wall height with **Off**, **Near exterior walls**
  and **Reveal focused room**. At **0 m**, cut walls and their doors disappear.
  Rear walls keep the main height. The banner names the focused room; an empty
  room target explains how to select and focus one. Unused cut controls hide.
- Toggle furniture, doors, glazing, names and people under **Visibility**.
- **Replay animation** replays the full 2.8-second build. It does not retrace.
- Use Tab and Enter/Space for room and desk selection, arrow keys for workspace
  tabs, and Escape to close Import without clearing the model selection.

## Admin page

`admin.html` is where an administrator lays out the organisation's sites,
buildings and floors, puts floor plans on the floors, and decides who may sign
in and what they may do. It writes through the operator API as the signed-in
person, and shows only the sections their capabilities allow; the server
checks again on every request.

- A sidebar holds the place tree, a place search (⌘K or Ctrl+K), Floor plans
  and Organisation settings; each page has a header with breadcrumbs, its
  actions and tabs.
- **Overview** counts places and plans by status and lists what needs an
  admin: floors with no current plan, plans on no floor, failed plans.
- **Create site** is a step-by-step dialog (details, location, buildings,
  summary). Buildings, floors and deletes use dialogs; a floor's **Add floor
  plan** imports a file or uses a plan already imported.
- **Floor plans** filters every plan by status and placement.
- **Access** (`identity.manage`): **People** to invite, disable, reset and
  give roles; **Roles**; **API tokens** for scripts; **Single sign-on**
  through Microsoft Entra ID, Google Workspace, Okta or another provider; **Sign-in settings** (password
  sign-in, anonymous viewing, session lifetimes); and the **Audit log** and
  **Event subscriptions**, below. **Your
  tokens** (`tokens.own`) holds the signed-in person's own tokens. A new token
  or code is shown once, with a button to copy it.
- **Audit log** (`events:ListEvents`) lists what changed and every refused
  request, newest first, as a sentence with who did it and when; refusals
  carry a badge. It filters by what happened (an event type, or a whole
  area), who (a person, an application token or Spaceweave itself), which
  resource (a resource name or the start of one) and when (the last hour,
  day or week, or a range), and loads older events on request. Opening a row
  shows each changed field before and after, the request it was part of, how
  the actor signed in, and the whole event.
- **Event subscriptions** (`events:ListSubscriptions`) send events to a URL
  as they happen: an exact type, a whole area or every event. A new
  subscription's signing secret is shown once; making a new one keeps the
  old one signing for 24 hours. Each subscription can be edited, turned off
  and on, sent a test event or deleted, and lists its deliveries with every
  attempt, the receiver's answer and how long it took, with **Redeliver** to
  send one again. One whose deliveries fail for three days is turned off,
  and says so.

## Signing in

`login.html`, `setup.html` and `accept.html` are open to anyone; every other
page sends a browser that isn't signed in to `login.html?next=…`, and back
afterwards (`safeNext` follows only a path on this site). A new server's
sign-in page goes on to `setup.html`, which creates the first administrator
with the setup code and then offers to name the organisation. `accept.html`
chooses a password with an invitation or reset code; an invitation link
carries the code in its fragment, which never reaches a server's logs.
`js/auth/model.js` holds the checks (mirroring `internal/identity/core`) and
is tested in Node.

When single sign-on is set up, `login.html` shows a **Sign in with …** button
for each provider (from `GET /api/v1/sign-in-options`), carrying `next` on to
`/auth/sign-in/<provider>`. A refused sign-in comes back as `?error=<reason>`,
which the page explains. With password sign-in off, the password form waits
behind **Sign in with a password**, for administrators. The admin page's
**Single sign-on** section asks which identity provider you use (Microsoft Entra
ID, Google Workspace, Okta or another OpenID Connect provider), then shows that
provider's setup steps and fields, with the redirect URI to register, and
checks the provider once it is saved.

The floor plans page shows the signed-in person's menu, with **Sign out**, and
hides import, edit and review controls from someone without `plans.edit` or
`plans.review` (`js/account.js`, through `data-needs` attributes). A request
that comes back 401 sends the browser to sign in.

Its look is in `admin.css`, built only from the theme tokens, so a brand's
theme and dark mode apply to it as to the main page. `js/admin/model.js` holds
the state, counts, filters and form checks (mirroring `internal/workplace/core`)
and is tested in Node; `js/admin/main.js` is the DOM wiring and
`js/admin/icons.js` its line icons.

## Theme and brand

The ◐ button in the masthead picks the page's theme: **Auto** follows the
system's light or dark mode, or a named theme fixes one. The pick is kept per
browser. Themes set `data-theme-mode` and `data-theme-name` on `<html>`, and the
page's colours, font and corner radius are the CSS variables listed in
`js/brand/tokens.js`. `js/brand/boot.js` applies the pick before the first
paint.

Served by `spaceweave serve`, the page loads the brand: `/api/v1/branding/theme.css`
after `styles.css`, the favicon, and the name, tagline and logos
(`js/brand/identity.js`). A brand's themes replace Light and Dark in the
picker. A static server has none of these, and the page keeps its own look.

## Styles

The **Appearance** picker reskins the same geometry. A skin is a block of CSS custom
properties on `.stage-wrap[data-skin="…"]` in `styles.css`, plus a catalogue entry
in `js/skins.js`. The properties cover colours, edge stroke, shading range, an
SVG filter, pencil hatching, corner rounding and facet count. The renderer reads
them with `getComputedStyle`, so adding a skin needs no JavaScript.
`test/skins.test.js` fails if a skin leaves out a token.

| Skin | Look |
|---|---|
| Model | Shaded materials; follows the system's light/dark mode |
| Clay | All-white architectural massing model, terracotta seating, soft ground shadow |
| Blueprint | Hidden-line white linework on blue paper, monospace labels |
| Sketch | Wobbly ink lines from an SVG turbulence filter, pencil hatching, watercolour fills, handwritten labels |
| Neon | Dark, glowing cyan edges, hot-pink wall caps |
| Pastel | Flat isometric illustration with no outlines, bold shading and rounded furniture |

`?skin=sketch` links to a style directly, and the viewer's last choice is
remembered. Sketch's wobble and Neon's glow show while the picture is still
and are dropped while it moves, with either renderer; repainting them every
frame would halve the frame rate. With the WebGL renderer the pencil hatching
is drawn by the shader, so it stays on while the picture moves.

## How it works

| File | Role |
|---|---|
| `js/plans/*.js` | One traced plan per module, in metres: walls with door and window openings, rooms, furniture, people. `index.js` is the picker's catalogue; plans load on demand |
| `js/plans/kit.js` | Shared tracing helpers (openings, furniture shorthands, pixel-to-metre conversion) and the contract a plan module must export |
| `js/projection.js` | An orbiting parallel camera. Azimuth θ and elevation φ; φ = 90° is the source plan, θ = −45° with φ = 35.26° is true isometric |
| `js/geometry.js` | Walls carved at openings into prisms, furniture built from prisms, visible faces, and draw ordering |
| `js/render.js` | The scene the page talks to: the view, `d3.zoom`, the blocks, cutaway, labels, hover and edit outlines, and the tooltip. It draws the floor through a renderer |
| `js/gl/renderer.js` | The WebGL renderer, the default: the canvas under the stage, what is kept on the graphics card, and the order a frame is painted in. Blocks are sent once; a frame sends a matrix and a few numbers |
| `js/gl/buffers.js` | Blocks as vertex and outline bytes, each carrying its heights, build delay, colour index and a reference number for its wall or item |
| `js/gl/triangulate.js` | Ear clipping for room floors and floor patches, which can be concave and have holes |
| `js/gl/ground.js` | The slab, room floors, tiled patches and ground shadow as the same kind of bytes, built once per floor |
| `js/gl/span.js` | The heights a block is drawn between at a wall height, cut height and build progress: the shader's arithmetic in JavaScript, which tests hold the shader to |
| `js/gl/matrix.js` | The camera, zoom and canvas size as one matrix, and the drawing buffer's size |
| `js/gl/shaders.js` | The GLSL sources: block faces with shading, tile grid, hatching and highlights; outlines; and the pick |
| `js/gl/colours.js` | A skin's CSS colours as the colour table the shader looks up |
| `js/gl/picking.js` | What is under the pointer, read from one pixel of the floor drawn in reference numbers |
| `js/gl/pointer.js` | Hover, click and press on the canvas, answered by picking |
| `js/svg/renderer.js` | The SVG renderer, the fallback: D3 data joins of faces to SVG paths, shading, the ground and desk highlighting |
| `js/effects.js` | The Sketch and Neon filters both renderers apply at rest |
| `js/spaces.js` | How a room or a zone is named, classed and filled, for either renderer |
| `js/frame.js` | The rules every renderer shares, with no DOM: the drawing scale, build growth, cutaway settings and the height a block is drawn at |
| `js/renderer-choice.js` | Which renderer a page load uses: WebGL where the browser has WebGL2, SVG where it has not or when the URL says `?renderer=svg`. Nothing is remembered |
| `js/main.js` | Viewer state, explicit focus, controls and camera/build transitions |
| `js/workspace.js` | View/Review navigation, import dialog, selection details and source evidence |
| `js/selection.js` | Source-based selection details and containing-room lookup |
| `js/workbench.js` | Import, approval, processing, source packages and batched layer edits |

**Tracing.** Each plan is traced in source-image pixels and converted to metres
with its `SOURCE` calibration. On the Office plan, the bottom dimension chain
(4.08 + 6.56 + 4.18 + 2.30 + 2.22 m) lands on every wall it names to within one
pixel. The Corporate image turned out to be squashed about 13% horizontally, its
labelled room sizes disagreeing by axis, so `pxPerMetre` may be `[x, y]`.

`tools/overlay.mjs` draws a traced plan back over its source image (walls,
openings, rooms, zones and furniture footprints, with an optional metre grid), which is
how tracing errors were found:

```sh
node tools/overlay.mjs js/plans/pt-clinic.js ~/plans/clinic.png /tmp/clinic.svg --grid
rsvg-convert /tmp/clinic.svg -o /tmp/clinic.png
```

`test/plans.test.js` checks the invariants every plan must meet: rooms and
zones inside the outline and out of its voids, no two of them sharing floor
(measured by polygon intersection, allowing a tracing slip of 0.25 m² or 0.5%
of the smaller), openings on their walls, furniture inside the building, and
every prism projecting to finite screen points. A room is `kind: 'room'` (the
default) when walls enclose it, or `kind: 'zone'` for a named open-plan area.

**Depth.** The WebGL renderer uses the graphics card's depth buffer and sorts
nothing: each pixel keeps the nearest face, and only glazing is drawn after the
rest, blended over it. The SVG renderer, the fallback, has to paint faces far to
near. Sorting by a single depth value breaks when a long wall sits beside a small
chair, so it orders every pair of prisms whose screen boxes overlap by a
separating axis of their footprints and sorts the result topologically. Stacked
parts, such as a seat on its post or a lintel over a door, draw bottom up. Wall
junctions, where one wall tucks into another, are allowed a small overlap.

Typical cost: the Large floor is about 4,300 blocks, drawn as 46,000 triangles.
With the WebGL renderer a frame is redrawn in about 1.4 ms while the view turns
and in under 1 ms for the wall-height slider, the build animation and a drag in
the layout editor; pan, zoom and each of those run at the display's 60 frames a
second on every skin, with no frame over 19 ms, and the first picture is up
about 70 ms after the floor is asked for. Measured by the interaction trial on
one laptop at a device scale factor of 2.

## Measuring performance

Press **Alt+Shift+D** on the floor page, or open it with `?debug=1`, for the
performance overlay. It graphs the last minute while you use the page:

- **Frame**: the worst gap between animation frames in each quarter second,
  against a dashed line at the 34 ms budget from ADR 0016, with the p95,
  the peak and the frame rate.
- **Render** and **GPU**: the JavaScript time the scene spent drawing, and the
  time the graphics card spent drawing, in each quarter second, on one scale.
  GPU shows n/a on the SVG renderer or where the browser hides timer queries.
- **JS heap** and **Long tasks**: the page's JavaScript memory and the main
  thread time lost to tasks of 50 ms or more. Only Chrome reports these.
- **Server** (switch, off by default): the server's memory in RAM and CPU,
  streamed once a second while on, plus container memory, data memory,
  clean-ups and tasks. Needs the See runtime diagnostics permission.
- The renderer, block and triangle (or face) counts, DOM nodes and pixel ratio.

The overlay measures only while it is open. Its own cost is one animation
frame callback and a redraw four times a second.

The interaction trial drives every interaction in a real Chrome and reports
how smoothly each one ran: panning and zooming on every skin, and, on Model,
hovering across the floor, the wall-height slider, rotating the view, the
build animation, dragging a desk in the layout editor, selecting everything
there, zooming with everything selected, and the first picture after a floor
loads. It always runs on the Large floor, and it drives the page through
`globalThis.floorplan` and events at a point, so it does not depend on how the
picture is drawn.

To run it, start a Chrome of its own and keep its window visible and
uncovered for the whole run; a hidden or minimised window is given few frames,
and the trial stops when it sees that.

```sh
"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" \
  --remote-debugging-port=9267 --user-data-dir="$(mktemp -d)"   # its own profile, never yours
npm run serve                                                    # in another terminal
node tools/interaction-trial.mjs http://127.0.0.1:8000 out.json --baseline tools/baselines/large-floor.json --budget 'zoom.*.fps>=50'
```

It writes the measurements to `out.json`, prints a before and after table to
paste into a pull request, then `PASS` or `FAIL: <n> budget(s) missed`. It
exits 0 when every budget is met or none was given, 1 when one is missed, and
2 when the run cannot be trusted: a usage error, an unreadable baseline, a
throttled tab, an error thrown by the page, or a budget that matches nothing.
The trial opens and closes its own tab, at 1440 × 900 and a device scale
factor of 2 (`--scale` changes it). `--skins model,sketch` limits the skins
that pan and zoom run on. The site URL's own query string reaches the page.

A metric is named `<action>.<skin>.<measure>`, for example `zoom.sketch.fps`.

| Action | Skins | Measures |
|---|---|---|
| `pan`, `zoom` | every skin | `fps`, `p95FrameMs`, `maxFrameMs`, `renderMs` |
| `hover`, `wallSlider`, `rotate`, `build`, `editDrag`, `zoomAllSelected` | `model` | `fps`, `p95FrameMs`, `maxFrameMs`, `renderMs` |
| `selectAll` | `model` | `nextFrameMs` |
| `load` | `model` | `firstPictureMs` |

`fps` is the median frames a second over the action, `p95FrameMs` the
95th-percentile frame time and `maxFrameMs` the longest frame. `renderMs` is
the page's own mean time to redraw, and is empty for an action that moves the
picture without redrawing it. `nextFrameMs` is the time from the key press to
the frame after the one that drew the selection, and `firstPictureMs` the time
from asking for a floor to its first frame.

A budget is a metric, `>=` or `<=`, and a number; `*` stands for any one
part of the name. `--budget` may be repeated, and a budget that matches no
measured metric is an error, so a misspelt name cannot pass. The trial holds no
budget of its own. The two sets in use:

```sh
# camera movement
--budget 'pan.*.fps>=50' --budget 'zoom.*.fps>=50'
# every action, added to the two above
--budget 'wallSlider.model.fps>=50' --budget 'rotate.model.fps>=50' --budget 'build.model.fps>=50' \
  --budget 'editDrag.model.fps>=50' --budget 'zoomAllSelected.model.fps>=50' \
  --budget '*.*.maxFrameMs<=100' --budget 'load.model.firstPictureMs<=1000'
```

`tools/baselines/large-floor.json` is the baseline: the trial's output for
the SVG renderer, recorded on the reference machine. Numbers from another
machine are not comparable with it, so a before and after table means
something only when both runs are from the same machine. Only budgets fail
the trial; being slower than the baseline does not. The trial needs a visible
browser window and a quiet machine, so it is not a CI job; `npm test` covers
its arithmetic (`tools/trial-metrics.mjs`).

## Limits of the trial

- The four built-in plans were traced by hand. The `spaceweave` worker
  traces new plans automatically, but only as well as it can read them (see
  the accuracy table above), which is why its plans arrive as drafts for a
  person to approve.
- Furniture is made of blocks, so round items are 6- to 16-sided prisms.
- With the WebGL renderer the depth buffer orders every face, chairs tucked
  under desks included. The SVG renderer's ordering is exact only for disjoint
  convex footprints: there a chair under a desk falls back to a centre-depth
  guess, which can be visibly wrong at some angles.
- Curved walls are approximated by straight segments, and the Suites patio
  railing is drawn as full-height glass.
- The WebGL renderer is the default and needs WebGL2. `?renderer=svg` selects
  the SVG renderer, which is also what draws where WebGL2 is missing or fails
  to start. The SVG renderer keeps pan and zoom smooth on the Large floor, but
  turning the view, the wall-height slider and the build animation run at a
  few frames a second there.
- The two renderers draw the same blocks, and differ in these ways:
  - Sketch's wobble and Neon's glow cover the whole WebGL picture, floors as
    well as blocks, and their strength is fixed on screen instead of growing
    with the zoom.
  - Sketch's hatching stays on while the WebGL picture moves.
  - WebGL outlines have no rounded joins, and where one wall tucks into
    another a junction can carry a short extra line.
  - Panes of glazing are blended in the order they were built, not back to
    front.
  - The ground shadow's soft edge is sixteen offset copies of the floor's
    shape, not a blur.
  - The tile grid is clipped to the tiled room's outline, not its bounding
    rectangle, and a zone's dashed outline restarts its dashes on each edge.
  - A shaded colour can differ by one step in 255 a channel.
  - With one desk hovered and another in keyboard focus, only the hovered one
    is highlighted on the canvas; the focused one keeps its focus ring.
- The frame-rate budgets were measured in one browser on one laptop. Older
  integrated graphics, phones and tablets have not been measured.
