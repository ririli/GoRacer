package engine

import (
	"strings"

	"golang.org/x/tools/go/ssa"
)

func (a *analysis) before(x, y *event) bool {
	if x.repeated || y.repeated {
		return false
	}
	return a.hb.reaches(x.end, y.start) && !a.hb.reaches(y.end, x.start)
}
func instructionReaches(x, y ssa.Instruction) bool {
	if x.Parent() != y.Parent() {
		return false
	}
	if x.Block() == y.Block() {
		for _, i := range x.Block().Instrs {
			if i == x {
				return true
			}
			if i == y {
				return false
			}
		}
	}
	seen := map[*ssa.BasicBlock]bool{}
	q := append([]*ssa.BasicBlock{}, x.Block().Succs...)
	for len(q) > 0 {
		b := q[len(q)-1]
		q = q[:len(q)-1]
		if b == y.Block() {
			return true
		}
		if !seen[b] {
			seen[b] = true
			q = append(q, b.Succs...)
		}
	}
	return false
}
func (a *analysis) computeLocks() {
	for _, f := range a.frames {
		for _, e := range f.events {
			if e.kind != "access" {
				continue
			}
			for _, lock := range f.events {
				if (lock.kind != "Lock" && lock.kind != "RLock") || lock.deferred || !a.before(lock, e) || len(lock.locations) != 1 {
					continue
				}
				valid := true
				for l := range lock.locations {
					valid = valid && a.unique(l)
				}
				for _, other := range f.events {
					if other == lock || other == e || other.deferred {
						continue
					}
					if !instructionReaches(lock.inst, other.inst) || !instructionReaches(other.inst, e.inst) {
						continue
					}
					if (other.kind == "Unlock" || other.kind == "RUnlock") && other.locations.MayAlias(lock.locations) {
						valid = false
					}
					// Unknown ordinary callees may release a lock. Do not inherit a
					// must-lock fact across an unmodeled call effect.
					if c, ok := other.inst.(*ssa.Call); ok && other.kind == "" {
						if _, builtin := c.Common().Value.(*ssa.Builtin); !builtin {
							valid = false
						}
					}
				}
				if valid {
					for l := range lock.locations {
						e.locks[l] = lock.kind
					}
				}
			}
		}
	}
}
func commonLock(x, y *event) bool {
	for l, mode := range x.locks {
		if other, ok := y.locks[l]; ok && (mode == "Lock" || other == "Lock") {
			return true
		}
	}
	return false
}
func (a *analysis) peers(e *event, kinds ...string) []*event {
	want := map[string]bool{}
	for _, k := range kinds {
		want[k] = true
	}
	var out []*event
	for _, other := range a.events {
		if want[other.kind] && e.locations.MayAlias(other.locations) {
			out = append(out, other)
		}
	}
	return out
}
func (a *analysis) synchronization() {
	for _, recv := range a.events {
		if recv.kind != "recv" || recv.conditional || recv.repeated {
			continue
		}
		sends := a.peers(recv, "send")
		recvs := a.peers(recv, "recv")
		closes := a.peers(recv, "close")
		if len(sends) == 1 && len(recvs) == 1 && len(closes) == 0 {
			s := sends[0]
			if !s.repeated && !s.conditional && a.sameObject(s, recv) {
				a.hb.add(s.start, recv.end)
				for l := range s.locations {
					if ch, ok := l.Root.(*ssa.MakeChan); ok {
						if capacity, known := integer(ch.Size); known && capacity == 0 {
							a.hb.add(recv.start, s.end)
						}
					}
				}
			}
		}
		// A receive from a channel with no sends can only complete after close.
		// With buffered messages present it may instead consume an earlier send.
		if len(sends) == 0 && len(closes) == 1 {
			c := closes[0]
			if !c.repeated && !c.conditional && a.sameObject(c, recv) {
				a.hb.add(c.start, recv.end)
			}
		}
	}
	for _, wait := range a.events {
		if wait.kind != "wgWait" || wait.repeated || wait.conditional {
			continue
		}
		ops := a.peers(wait, "wgAdd", "wgDone", "wgWait")
		var adds, dones []*event
		var count, finished int64
		valid := true
		for _, op := range ops {
			if !a.sameObject(op, wait) || op.repeated || op.conditional {
				valid = false
				break
			}
			if op.kind == "wgWait" {
				continue
			}
			delta, known := wgDelta(op)
			if !known || delta == 0 {
				valid = false
				break
			}
			if delta > 0 {
				adds = append(adds, op)
				count += delta
			} else {
				dones = append(dones, op)
				finished -= delta
			}
		}
		if !valid || count == 0 || count != finished {
			continue
		}
		for _, add := range adds {
			if !a.before(add, wait) {
				valid = false
			}
			for _, done := range dones {
				if !a.before(add, done) {
					valid = false
				}
			}
		}
		if valid {
			for _, done := range dones {
				a.hb.add(done.start, wait.end)
			}
		}
	}
}
func wgDelta(e *event) (int64, bool) {
	if e.kind == "wgDone" {
		return -1, true
	}
	c, ok := e.inst.(ssa.CallInstruction)
	if !ok {
		return 0, false
	}
	args := c.Common().Args
	if len(args) == 0 {
		return 0, false
	}
	return integer(args[len(args)-1])
}
func root(g *goroutine) *goroutine {
	for g.parent != nil {
		g = g.parent
	}
	return g
}
func ancestor(x, y *goroutine) bool {
	for y != nil {
		if y == x {
			return true
		}
		y = y.parent
	}
	return false
}
func relation(x, y *goroutine) string {
	if x == y {
		return "repeated-instance"
	}
	if ancestor(x, y) || ancestor(y, x) {
		return "parent-child"
	}
	if root(x) == root(y) {
		return "common-ancestor"
	}
	return "different-roots"
}
func (a *analysis) markParallelTests() {
	for _, e := range a.events {
		if e.kind == "parallel" {
			root(e.f.g).parallel = true
		}
	}
}
func (a *analysis) canCooccur(x, y *event) bool {
	if x.f.g == y.f.g && !x.f.g.repeated {
		return false
	}
	// Independent test roots execute serially unless parallelism is requested.
	// Their escaped child goroutines may outlive the test, so are not excluded.
	rx, ry := root(x.f.g), root(y.f.g)
	if rx != ry && isTest(rx.root) && isTest(ry.root) && x.f.g == rx && y.f.g == ry && !rx.parallel && !ry.parallel {
		return false
	}
	// Compare the calls/spawns in the nearest shared invocation. Mutually
	// unreachable branches cannot co-occur, unless a loop/summary repeats them.
	xs := map[*frame]*event{}
	xe := x
	for f := x.f; f != nil; f = f.parent {
		xs[f] = xe
		xe = f.caller
	}
	ye := y
	for f := y.f; f != nil; f = f.parent {
		if xx, ok := xs[f]; ok && xx != nil && ye != nil {
			if xx != ye && !xx.repeated && !ye.repeated && !f.repeated && !instructionReaches(xx.inst, ye.inst) && !instructionReaches(ye.inst, xx.inst) {
				return false
			}
			break
		}
		ye = f.caller
	}
	return true
}
func (a *analysis) addFinding(kind string, x, y *event, reason string) {
	p := a.prog.Fset.Position(x.inst.Pos())
	q := p
	if y != nil {
		q = a.prog.Fset.Position(y.inst.Pos())
	}
	if !p.IsValid() {
		return
	}
	key := kind + "|" + p.String() + "|" + q.String()
	r := ""
	uncertain := !x.locations.Known() || x.repeated
	if y != nil {
		r = relation(x.f.g, y.f.g)
		uncertain = uncertain || !y.locations.Known() || y.repeated
	}
	if a.seenFindings[key] {
		for i := range a.report.Findings {
			f := &a.report.Findings[i]
			if f.Kind == kind && f.First == p && f.Second == q {
				f.Uncertain = f.Uncertain || uncertain
				if f.Relation != r {
					f.Relation = "multiple-contexts"
				}
				break
			}
		}
		return
	}
	a.seenFindings[key] = true
	a.report.Findings = append(a.report.Findings, Finding{Kind: kind, First: p, Second: q, Reason: reason, Relation: r, Uncertain: uncertain})
}
func (a *analysis) checkPairs() error {
	var accesses []*event
	for _, e := range a.events {
		if e.kind == "access" {
			accesses = append(accesses, e)
		}
	}
	// Index candidate accesses by allocation root before comparing field paths.
	// Unknown objects still participate against every access; they are not lost.
	byRoot := map[ssa.Value][]int{}
	var unknown []int
	for i, e := range accesses {
		roots := map[ssa.Value]bool{}
		for l := range e.locations {
			if l.Unknown {
				unknown = append(unknown, i)
				break
			}
			roots[l.Root] = true
		}
		for r := range roots {
			byRoot[r] = append(byRoot[r], i)
		}
	}
	for i, x := range accesses {
		if err := a.options.Context.Err(); err != nil {
			return err
		}
		candidates := map[int]bool{}
		for _, j := range unknown {
			if j >= i {
				candidates[j] = true
			}
		}
		for l := range x.locations {
			if l.Unknown {
				for j := i; j < len(accesses); j++ {
					candidates[j] = true
				}
			} else {
				for _, j := range byRoot[l.Root] {
					if j >= i {
						candidates[j] = true
					}
				}
			}
		}
		for j := range candidates {
			y := accesses[j]
			if (!x.write && !y.write) || (x.atomic && y.atomic) || !x.locations.MayAlias(y.locations) || !a.canCooccur(x, y) {
				continue
			}
			a.report.Stats.CandidatePairs++
			if commonLock(x, y) {
				a.report.Stats.LockedPairs++
				continue
			}
			if a.before(x, y) || a.before(y, x) {
				a.report.Stats.OrderedPairs++
				continue
			}
			a.addFinding("data-race", x, y, "possibly overlapping memory accesses, at least one write, without proven common lock or happens-before")
		}
	}
	for _, x := range a.events {
		if x.kind == "close" {
			for _, y := range a.peers(x, "send", "close") {
				if x == y && !x.repeated {
					continue
				}
				if y.kind == "close" {
					a.addFinding("channel-close", x, y, "channel may be closed more than once")
					continue
				}
				if a.before(y, x) {
					continue
				}
				a.addFinding("channel-send-close", y, x, "send is not proven to complete before channel close")
			}
		}
		if x.kind == "wgDone" || x.kind == "wgAdd" {
			delta, known := wgDelta(x)
			if !known {
				a.diagnostics["nonconstant WaitGroup counter change"] = true
				continue
			}
			if delta >= 0 {
				continue
			}
			var preceding int64
			for _, add := range a.peers(x, "wgAdd") {
				n, ok := wgDelta(add)
				if ok && n > 0 && a.sameObject(add, x) && a.before(add, x) {
					preceding += n
				}
			}
			if preceding < -delta {
				a.addFinding("waitgroup-order", x, nil, "counter decrement lacks a proven preceding positive Add")
			}
			var positive, negative int64
			allKnown := true
			for _, op := range a.peers(x, "wgAdd", "wgDone") {
				d, ok := wgDelta(op)
				if !ok || op.repeated || op.conditional || !a.sameObject(op, x) {
					allKnown = false
					break
				}
				if d > 0 {
					positive += d
				} else {
					negative -= d
				}
			}
			if allKnown && negative > positive {
				a.addFinding("waitgroup-counter", x, nil, "modeled decrements exceed positive additions; counter may become negative")
			}
		}
		if x.kind == "wgAdd" {
			delta, known := wgDelta(x)
			if !known || delta <= 0 {
				continue
			}
			for _, w := range a.peers(x, "wgWait") {
				if a.canCooccur(x, w) && !a.before(x, w) && !a.before(w, x) {
					a.addFinding("waitgroup-add-wait", x, w, "positive Add may race with Wait; phase/counter state is not proven safe")
				}
			}
		}
	}
	return nil
}
func (a *analysis) testingAPIs() {
	for _, e := range a.events {
		if !strings.HasPrefix(e.kind, "test") {
			continue
		}
		g := e.f.g
		r := root(g)
		if !isTest(r.root) || g == r {
			continue
		}
		if e.kind == "testexit" {
			a.addFinding("testing-goroutine", e, nil, "test termination API called outside the test goroutine")
		}
		if e.kind == "testlog" && !a.hb.reaches(e.end, r.exit) {
			a.addFinding("testing-lifetime", e, nil, "test may finish before the child goroutine logs")
		}
	}
}
