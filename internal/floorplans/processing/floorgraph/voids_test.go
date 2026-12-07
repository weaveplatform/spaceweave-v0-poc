package floorgraph

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/floorplans/processing/plan"
)

func polyOf(ps [][2]float64) []Point {
	out := make([]Point, len(ps))
	for i, p := range ps {
		out[i] = P(p[0], p[1])
	}
	return out
}

// atrium is a 20 × 16 m floor with a 6 × 5 m void drawn as loose edges, not
// walls: a slab edge and, 0.2 m in, a balustrade, each with a gap of a few
// centimetres where it stops short of the next line, and a lift shaft
// standing in the void.
func atrium() Input {
	return Input{
		Walls: append(box(0, 0, 1000, 800), box(420, 300, 480, 350)...),
		Edges: []Segment{
			{A: P(300, 250), B: P(600, 250)},
			{A: P(600, 250), B: P(600, 500)},
			{A: P(600, 500), B: P(300, 500)},
			{A: P(300, 500), B: P(300, 253)},
			{A: P(310, 260), B: P(588, 260)},
			{A: P(590, 262), B: P(590, 490)},
			{A: P(590, 490), B: P(310, 490)},
			{A: P(310, 490), B: P(310, 260)},
		},
		Voids:    []Point{P(450, 420), P(350, 300)},
		Labels:   []Label{{At: P(450, 420), Text: "ATRIUM", Height: 10, Kind: LabelName}},
		Openings: []Opening{{A: P(0, 300), B: P(0, 345), Kind: Door, Weight: 1}},
		Scale:    scale50,
		Coverage: -1,
	}
}

func TestUnitVoidLeftOpen(t *testing.T) {
	r := mustBuild(t, atrium())
	if len(r.Trace.Voids) != 1 {
		t.Fatalf("voids %v", r.Trace.Voids)
	}
	if slices.Contains(roomNames(r), "ATRIUM") {
		t.Errorf("the void's label named a room: %v", roomNames(r))
	}
	// The void is a hole: no room has its middle, but the shaft in it is a
	// room still.
	for _, rm := range r.Trace.Rooms {
		if inside(P(450, 420), polyOf(rm.Polygon)) {
			t.Errorf("room %s %q floors the void", rm.ID, rm.Name)
		}
	}
	if !slices.ContainsFunc(
		r.Trace.Rooms,
		func(rm plan.Room) bool { return inside(P(450, 325), polyOf(rm.Polygon)) },
	) {
		t.Errorf("the shaft in the void is no room: %v", roomNames(r))
	}
	v := polyOf(r.Trace.Voids[0])
	// The hole is inside the innermost line, the balustrade: 5.6 × 4.6 m
	// less the 1.2 × 1 m shaft.
	if a := math.Abs(signedArea(v)) / (50 * 50); a < 23 || a > 25 {
		t.Errorf("void %.1f m², want about 24.6", a)
	}
	if !slices.Contains(r.Caveats, "1 void (an atrium, a light well) was left open, not floored.") {
		t.Errorf("caveats %v", r.Caveats)
	}
}

func TestUnitVoidMissed(t *testing.T) {
	for name, in := range map[string]Input{
		// A gap a stair's width wide: the floor round it leaks in, and
		// that is no void.
		"leak": func() Input {
			in := atrium()
			in.Edges[0].A, in.Edges[4].A = P(400, 250), P(400, 260)
			return in
		}(),
		"no scale": func() Input {
			in := atrium()
			in.Scale = Scale{}
			return in
		}(),
		"on a line": func() Input {
			in := atrium()
			in.Voids = []Point{P(300, 400)}
			return in
		}(),
		"boxed in": func() Input {
			in := atrium()
			in.Voids = []Point{P(800, 600)}
			in.Edges = append(in.Edges, box(785, 585, 815, 615)...)
			return in
		}(),
		"outside": func() Input {
			in := atrium()
			in.Voids = []Point{P(1200, 400)}
			return in
		}(),
	} {
		t.Run(name, func(t *testing.T) {
			r, err := Build(in)
			if err != nil {
				t.Fatal(err)
			}
			checkResult(t, r)
			if len(r.Trace.Voids) != 0 || !slices.ContainsFunc(r.Caveats, func(c string) bool {
				return strings.Contains(c, "in no closed area, so the floor round")
			}) {
				t.Errorf("voids %v caveats %v", r.Trace.Voids, r.Caveats)
			}
		})
	}
}

// A void drawn with walls round it (a light well's walls) needs no edges.
func TestUnitVoidInWalls(t *testing.T) {
	in := Input{
		Walls:    append(box(0, 0, 1000, 800), box(300, 250, 600, 500)...),
		Voids:    []Point{P(450, 375), P(450, 375), P(math.NaN(), 0)},
		Scale:    scale50,
		Coverage: -1,
	}
	r := mustBuild(t, in)
	if len(r.Trace.Voids) != 1 || len(r.Trace.Rooms) != 1 {
		t.Errorf("voids %v rooms %v", r.Trace.Voids, roomNames(r))
	}
}

func TestUnitRdpRingDegenerate(t *testing.T) {
	if rdpRing([]Point{P(0, 0), P(1, 0), P(2, 0)}, 1) != nil {
		t.Error("three points are no ring")
	}
	if rdpRing([]Point{P(0, 0), P(1, 0), P(2, 0), P(3, 0)}, 0.1) != nil {
		t.Error("a flat ring has no area")
	}
}

// A void label whose edges leave a gap wider than the seal floods the
// floor round it. Where that floor is closed further out, the flood holds
// other rooms' names: it is floor, and stays floor.
func TestUnitVoidFloodHoldingARoomsName(t *testing.T) {
	in := atrium()
	// The building runs on east past a partition, so the floor round the
	// void is under half of it and the flood's cap doesn't stop it.
	in.Walls = append(
		append(box(0, 0, 2000, 800), wall(900, 0, 900, 800)),
		box(420, 300, 480, 350)...)
	in.Edges = in.Edges[:3] // the slab edge open on one side, the balustrade gone
	in.Voids = []Point{P(450, 420)}
	in.Labels = append(
		in.Labels,
		Label{At: P(800, 600), Text: "OPEN PLAN", Height: 10, Kind: LabelName},
	)
	r := mustBuild(t, in)
	if len(r.Trace.Voids) != 0 {
		t.Errorf("the floor round a leaking void was taken out: %v", r.Trace.Voids)
	}
	if !slices.Contains(roomNames(r), "OPEN PLAN") {
		t.Errorf("rooms %v, want the floor named", roomNames(r))
	}
}

var plantR = 0.3

// crossedVoid is a 20 × 16 m floor with a 6 × 5 m void marked the way plans
// mark one: its outline, both diagonals across it on the wall layer, and
// "Atrium Void" written in the top triangle. A plant stands in the void (the
// floor below seen through it) and another on the floor.
func crossedVoid() Input {
	// The outline's top has a 1.2 m door the front end didn't read: wider
	// than the seal, so only the cross's corners close it.
	walls := slices.Concat(box(0, 0, 1000, 800), []Segment{
		wall(300, 250, 480, 250), wall(540, 250, 600, 250),
		wall(600, 250, 600, 500), wall(600, 500, 300, 500), wall(300, 500, 300, 250),
		{A: P(300, 250), B: P(600, 500)},
		{A: P(300, 500), B: P(600, 250)},
	})
	return Input{
		Walls:  walls,
		Voids:  []Point{P(450, 300)},
		Labels: []Label{{At: P(450, 300), Text: "Atrium Void", Height: 10, Kind: LabelName}},
		Furniture: []plan.Item{
			{Type: "plant", X: 350, Y: 380, R: &plantR},
			{Type: "plant", X: 150, Y: 150, R: &plantR},
		},
		Openings: []Opening{{A: P(0, 300), B: P(0, 345), Kind: Door, Weight: 1}},
		Scale:    scale50,
		Coverage: -1,
	}
}

// TestUnitVoidCross: the diagonals are the void's mark, not walls. The whole
// outline is the void, empty: no room, no wall across it, no furniture.
func TestUnitVoidCross(t *testing.T) {
	r := mustBuild(t, crossedVoid())
	if len(r.Trace.Voids) != 1 {
		t.Fatalf("voids %v caveats %v", r.Trace.Voids, r.Caveats)
	}
	if a := math.Abs(signedArea(polyOf(r.Trace.Voids[0]))) / (50 * 50); a < 28 || a > 31 {
		t.Errorf("void %.1f m², want the whole 6 × 5 m outline", a)
	}
	for _, rm := range r.Trace.Rooms {
		for _, p := range []Point{P(450, 300), P(350, 375), P(550, 375), P(450, 460)} {
			if inside(p, polyOf(rm.Polygon)) {
				t.Errorf("room %s %q floors the void at %v", rm.ID, rm.Name, p)
			}
		}
	}
	for _, w := range r.Trace.Walls {
		if w.From[0] != w.To[0] && w.From[1] != w.To[1] {
			t.Errorf("wall %s runs across the void: %v → %v", w.ID, w.From, w.To)
		}
	}
	if len(r.Trace.Furniture) != 1 || r.Trace.Furniture[0].X != 150 {
		t.Errorf("furniture %+v", r.Trace.Furniture)
	}
	for _, c := range []string{
		"1 void's cross (the diagonals drawn over it) was taken out, not read as walls.",
		"1 furniture item standing in a void was left out.",
	} {
		if !slices.Contains(r.Caveats, c) {
			t.Errorf("no caveat %q in %v", c, r.Caveats)
		}
	}
}

// TestUnitVoidCrossKept: lines that cross are walls unless they are a void's
// mark: with no void inside them, no outline joining their ends (a plus of
// walls), or meeting near an end.
func TestUnitVoidCrossKept(t *testing.T) {
	diag := []seg{
		newSeg(P(300, 250), P(600, 500), unit(sub(P(600, 500), P(300, 250))), -1, 0, 0, false),
		newSeg(P(300, 500), P(600, 250), unit(sub(P(600, 250), P(300, 500))), -1, 0, 0, false),
	}
	plus := []seg{
		newSeg(P(300, 375), P(600, 375), P(1, 0), 0, 0, 0, false),
		newSeg(P(450, 250), P(450, 500), P(0, 1), 1, 0, 0, false),
	}
	tee := []seg{
		newSeg(P(300, 250), P(600, 500), unit(sub(P(600, 500), P(300, 250))), -1, 0, 0, false),
		newSeg(P(330, 500), P(600, 500), P(1, 0), 0, 0, 0, false),
		newSeg(P(580, 520), P(640, 440), unit(sub(P(640, 440), P(580, 520))), -1, 0, 0, false),
	}
	for name, c := range map[string]struct {
		segs []seg
		at   []Point
	}{
		"no void":         {diag, nil},
		"void outside":    {diag, []Point{P(800, 700)}},
		"void not finite": {diag, []Point{P(math.NaN(), 300)}},
		"on the grid":     {plus, []Point{P(400, 300)}},
		"near an end":     {tee, []Point{P(600, 480)}},
	} {
		walls, ink, n := dropVoidCrosses(c.segs, nil, c.at)
		if n != 0 || len(walls) != len(c.segs) || len(ink) != 0 {
			t.Errorf("%s: %d crosses, %d walls left", name, n, len(walls))
		}
	}
	// Drawn round, one line a wall and the other loose ink: still the
	// mark. Only the two diagonals go, and the four sides join the ink.
	outline, _ := cleanWalls(box(300, 250, 600, 500))
	walls, ink, n := dropVoidCrosses(slices.Concat(outline, diag[:1]), diag[1:], []Point{P(450, 300)})
	if n != 1 || len(walls) != len(outline) || len(ink) != 4 {
		t.Errorf("wall and ink: %d crosses, %d walls, %d ink left", n, len(walls), len(ink))
	}
	// The same X with one side of its outline undrawn is two walls.
	if _, _, n := dropVoidCrosses(slices.Concat(outline[1:], diag), nil, []Point{P(450, 300)}); n != 0 {
		t.Errorf("open on one side: %d crosses", n)
	}
	// Parallel and zero-length lines cross nothing.
	z := newSeg(P(400, 300), P(400, 300), P(1, 0), 0, 0, 0, false)
	if voidCross(diag[0], diag[0], []Point{P(450, 300)}) || voidCross(z, diag[1], []Point{P(450, 300)}) {
		t.Error("parallel or empty lines crossed")
	}
}
