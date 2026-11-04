package game

import (
	"encoding/json"
	"testing"
	"time"
)

func newHopper(t *testing.T, n int) (*hopperGame, *fakeOutbox) {
	t.Helper()
	seats := make([]int, n)
	for i := range seats {
		seats[i] = i
	}
	fo := newFakeOutbox(seats...)
	g := newHopperGame(fo, 1).(*hopperGame)
	for i := 0; i < n; i++ {
		g.AddPlayer("p", "")
	}
	return g, fo
}

func TestHopperObstacleAtIsPeriodic(t *testing.T) {
	l := hopLane{Kind: hopRoad, Dir: 1, Speed: 0, Block: 2, Gap: 3, Offset: 0} // period 5, static
	// block occupies u in [0,2); gap [2,5)
	if !l.obstacleAt(0, 0.5) || !l.obstacleAt(0, 1.5) {
		t.Fatal("expected block at u=0.5,1.5")
	}
	if l.obstacleAt(0, 2.5) || l.obstacleAt(0, 4.5) {
		t.Fatal("expected gap at u=2.5,4.5")
	}
	if !l.obstacleAt(0, 5.5) { // wraps: 5.5 -> u=0.5
		t.Fatal("expected periodic wrap at 5.5")
	}
}

func TestHopperHopMovesAndScores(t *testing.T) {
	g, _ := newHopper(t, 1)
	g.start()
	p := g.players[0]
	startFX := p.fx
	g.hop(p, hopInput{dy: 1})
	if p.row != 1 || p.score != hopFwdPoints || p.bestRow != 1 {
		t.Fatalf("forward hop: row=%d score=%d best=%d", p.row, p.score, p.bestRow)
	}
	// hopping back does not re-award forward points
	g.hop(p, hopInput{dy: -1})
	if p.row != 0 || p.score != hopFwdPoints {
		t.Fatalf("back hop should not score: row=%d score=%d", p.row, p.score)
	}
	g.hop(p, hopInput{dx: 1})
	if p.fx != startFX+1 {
		t.Fatalf("sideways hop fx=%v want %v", p.fx, startFX+1)
	}
}

func TestHopperDrownsOffLogAndRidesOnLog(t *testing.T) {
	g, _ := newHopper(t, 1)
	g.start()
	p := g.players[0]
	lv := hopLevels[0]
	// find a water lane (dir +1, speed 2, block 3, gap 3, offset 0 is row 5)
	p.row = 5
	// gap position: center 4.5 -> u=4.5 in [3,6) gap -> drown
	p.fx = 4
	g.resolveTick(p, 0)
	if p.alive || p.lives != hopStartLives-1 {
		t.Fatalf("expected drown: alive=%v lives=%d", p.alive, p.lives)
	}
	// on a log: center 1.5 -> u=1.5 in [0,3) -> ride, fx drifts right
	g.spawn(p)
	p.row = 5
	p.fx = 1
	before := p.fx
	g.resolveTick(p, 0)
	if !p.alive {
		t.Fatal("riding a log should keep the frog alive")
	}
	if p.fx <= before {
		t.Fatalf("log should carry frog right: fx %v -> %v", before, p.fx)
	}
	_ = lv
}

func TestHopperHomeFillAndLevelAdvance(t *testing.T) {
	g, _ := newHopper(t, 1)
	g.start()
	p := g.players[0]
	lv := hopLevels[0]
	homeRow := len(lv.Lanes) - 1
	// fill all but the last slot directly
	for i := range p.homes {
		p.homes[i] = true
	}
	p.homes[len(p.homes)-1] = false
	p.homesDone = len(p.homes) - 1
	// land the frog on the last open slot
	p.row = homeRow
	p.fx = float64(lv.HomeCols[len(lv.HomeCols)-1])
	g.resolveTick(p, 0)
	if p.level != 1 {
		t.Fatalf("filling every slot should advance the level, got level=%d", p.level)
	}
	if len(p.homes) != len(hopLevels[1].HomeCols) || p.homesDone != 0 {
		t.Fatalf("new level should reset home progress: homes=%d done=%d", len(p.homes), p.homesDone)
	}
}

func TestHopperHedgeLandingKills(t *testing.T) {
	g, _ := newHopper(t, 1)
	g.start()
	p := g.players[0]
	lv := hopLevels[0]
	p.row = len(lv.Lanes) - 1
	p.fx = 0 // column 0 is not a home slot in level 0 (slots start at 1)
	g.resolveTick(p, 0)
	if p.alive || p.lives != hopStartLives-1 {
		t.Fatalf("landing on the hedge should kill: alive=%v lives=%d", p.alive, p.lives)
	}
}

func TestHopperQueuesHopsAndCaps(t *testing.T) {
	g, _ := newHopper(t, 1)
	g.start()
	p := g.players[0]
	for i := 0; i < hopInputQueueMax+3; i++ {
		raw, _ := json.Marshal(ClientMsg{T: MsgInput, DY: 1})
		g.Command(0, false, raw)
	}
	if len(p.inQ) != hopInputQueueMax {
		t.Fatalf("queue should cap at %d, got %d", hopInputQueueMax, len(p.inQ))
	}
}

func TestHopperHomeSnapTolerance(t *testing.T) {
	g, _ := newHopper(t, 1)
	g.start()
	p := g.players[0]
	lv := hopLevels[0]
	p.row = len(lv.Lanes) - 1
	p.fx = float64(lv.HomeCols[0]) + 0.4 // fractional, within tolerance of slot 0
	g.resolveTick(p, 0)
	if !p.homes[0] || p.homesDone != 1 {
		t.Fatalf("a near-slot landing should score: homes0=%v done=%d", p.homes[0], p.homesDone)
	}
	if p.lives != hopStartLives {
		t.Fatalf("near-slot landing should not cost a life: lives=%d", p.lives)
	}
}

func TestHopperGameOverWhenAllDone(t *testing.T) {
	g, _ := newHopper(t, 2)
	g.start()
	g.players[0].dead = true
	g.players[1].finished = true
	g.players[1].score = 999
	g.checkOver()
	if g.phase != hopOver {
		t.Fatalf("phase=%s want over", g.phase)
	}
	if g.winner != 1 {
		t.Fatalf("winner=%d want 1 (higher score)", g.winner)
	}
}

func TestHopperStartAndTickProduceSnapshot(t *testing.T) {
	g, fo := newHopper(t, 1)
	raw, _ := json.Marshal(ClientMsg{T: MsgStart})
	g.Command(0, true, raw) // host starts
	g.Tick(time.Time{})
	v, ok := fo.last[0].(hopSnapshot)
	if !ok {
		t.Fatalf("seat 0 got %T, want hopSnapshot", fo.last[0])
	}
	if v.Ph != hopPlay || v.Me == nil || v.Me.Lives != hopStartLives {
		t.Fatalf("snapshot: ph=%s me=%+v", v.Ph, v.Me)
	}
}
