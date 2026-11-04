package game

import "math"

// Hopper is a Frogger-inspired realtime game. Each player crosses their OWN
// board (road lanes with traffic, then a river of logs to ride) to fill the home
// slots; clearing a level advances that player to the next one. Everyone plays
// the same level set, so a given level is identical for every player (fair race)
// without any per-player randomness: obstacle positions are a pure, periodic
// function of the level definition and the current tick, computed the same way
// on the server (for collision) and the client (for rendering). See hopper.go.

// Lane kinds.
const (
	hopSafe = "safe" // grass: no hazard (start row, medians)
	hopRoad = "road" // traffic: touching a vehicle kills
	hopWater = "water" // river: you must be riding a log, or you drown / are carried off
	hopHome = "home" // the goal row: land on an empty slot to score it
)

// hopLane is one horizontal row of a level. Obstacles are an infinite periodic
// train: a block of Block cells then a Gap, repeating, scrolling at Speed
// cells/second in direction Dir (-1 left, +1 right). Offset phases the train.
type hopLane struct {
	Kind   string
	Dir    int
	Speed  float64
	Block  int
	Gap    int
	Offset float64
}

// hopLevel is one board. Lanes run bottom (index 0, the start row) to top (the
// home row). HomeCols are the columns of the home slots in the top row.
type hopLevel struct {
	Name     string
	W        int
	Lanes    []hopLane
	HomeCols []int
	TimeSec  int
}

// obstacleAt reports whether column-centre cx sits on a lane obstacle at time t
// seconds. The train is periodic with period Block+Gap, so this wraps naturally
// and traffic/logs flow continuously across the board.
func (l hopLane) obstacleAt(t, cx float64) bool {
	if l.Block <= 0 {
		return false
	}
	p := float64(l.Block + l.Gap)
	u := math.Mod(cx-l.Offset-float64(l.Dir)*l.Speed*t, p)
	if u < 0 {
		u += p
	}
	return u < float64(l.Block)
}

// hopLevels is the v1 set: escalating lanes, speeds and gaps. Generic Frogger
// look (no totem theming), rendered with simple shapes on the client.
var hopLevels = []hopLevel{
	{
		Name: "Backroad", W: 13, TimeSec: 60,
		HomeCols: []int{1, 4, 6, 8, 11},
		Lanes: []hopLane{
			{Kind: hopSafe},
			{Kind: hopRoad, Dir: 1, Speed: 2.0, Block: 1, Gap: 5, Offset: 0},
			{Kind: hopRoad, Dir: -1, Speed: 2.5, Block: 1, Gap: 6, Offset: 2},
			{Kind: hopRoad, Dir: 1, Speed: 3.0, Block: 2, Gap: 6, Offset: 4},
			{Kind: hopSafe},
			{Kind: hopWater, Dir: 1, Speed: 2.0, Block: 3, Gap: 3, Offset: 0},
			{Kind: hopWater, Dir: -1, Speed: 2.5, Block: 3, Gap: 4, Offset: 2},
			{Kind: hopWater, Dir: 1, Speed: 1.5, Block: 4, Gap: 3, Offset: 5},
			{Kind: hopHome},
		},
	},
	{
		Name: "Rush Hour", W: 13, TimeSec: 55,
		HomeCols: []int{1, 4, 6, 8, 11},
		Lanes: []hopLane{
			{Kind: hopSafe},
			{Kind: hopRoad, Dir: -1, Speed: 3.0, Block: 1, Gap: 4, Offset: 0},
			{Kind: hopRoad, Dir: 1, Speed: 3.5, Block: 2, Gap: 5, Offset: 2},
			{Kind: hopRoad, Dir: -1, Speed: 4.0, Block: 1, Gap: 4, Offset: 1},
			{Kind: hopRoad, Dir: 1, Speed: 2.5, Block: 2, Gap: 6, Offset: 5},
			{Kind: hopSafe},
			{Kind: hopWater, Dir: -1, Speed: 3.0, Block: 3, Gap: 4, Offset: 0},
			{Kind: hopWater, Dir: 1, Speed: 2.0, Block: 2, Gap: 3, Offset: 3},
			{Kind: hopWater, Dir: -1, Speed: 3.5, Block: 3, Gap: 4, Offset: 6},
			{Kind: hopHome},
		},
	},
	{
		Name: "White Water", W: 15, TimeSec: 55,
		HomeCols: []int{1, 4, 7, 10, 13},
		Lanes: []hopLane{
			{Kind: hopSafe},
			{Kind: hopRoad, Dir: 1, Speed: 3.5, Block: 2, Gap: 5, Offset: 0},
			{Kind: hopRoad, Dir: -1, Speed: 4.0, Block: 1, Gap: 4, Offset: 3},
			{Kind: hopSafe},
			{Kind: hopWater, Dir: 1, Speed: 3.0, Block: 2, Gap: 2, Offset: 0},
			{Kind: hopWater, Dir: -1, Speed: 3.5, Block: 2, Gap: 3, Offset: 2},
			{Kind: hopWater, Dir: 1, Speed: 4.0, Block: 3, Gap: 3, Offset: 5},
			{Kind: hopWater, Dir: -1, Speed: 2.5, Block: 2, Gap: 2, Offset: 1},
			{Kind: hopHome},
		},
	},
	{
		Name: "Gridlock", W: 15, TimeSec: 50,
		HomeCols: []int{1, 4, 7, 10, 13},
		Lanes: []hopLane{
			{Kind: hopSafe},
			{Kind: hopRoad, Dir: -1, Speed: 4.5, Block: 1, Gap: 3, Offset: 0},
			{Kind: hopRoad, Dir: 1, Speed: 4.0, Block: 2, Gap: 4, Offset: 2},
			{Kind: hopRoad, Dir: -1, Speed: 5.0, Block: 1, Gap: 3, Offset: 1},
			{Kind: hopRoad, Dir: 1, Speed: 3.5, Block: 2, Gap: 4, Offset: 4},
			{Kind: hopSafe},
			{Kind: hopWater, Dir: 1, Speed: 4.0, Block: 2, Gap: 2, Offset: 0},
			{Kind: hopWater, Dir: -1, Speed: 4.5, Block: 2, Gap: 3, Offset: 3},
			{Kind: hopWater, Dir: 1, Speed: 3.0, Block: 3, Gap: 2, Offset: 6},
			{Kind: hopHome},
		},
	},
	{
		Name: "The Rapids", W: 15, TimeSec: 50,
		HomeCols: []int{1, 4, 7, 10, 13},
		Lanes: []hopLane{
			{Kind: hopSafe},
			{Kind: hopRoad, Dir: 1, Speed: 5.0, Block: 1, Gap: 3, Offset: 0},
			{Kind: hopRoad, Dir: -1, Speed: 4.5, Block: 2, Gap: 3, Offset: 2},
			{Kind: hopRoad, Dir: 1, Speed: 5.5, Block: 1, Gap: 3, Offset: 4},
			{Kind: hopSafe},
			{Kind: hopWater, Dir: -1, Speed: 5.0, Block: 2, Gap: 2, Offset: 0},
			{Kind: hopWater, Dir: 1, Speed: 4.5, Block: 2, Gap: 2, Offset: 2},
			{Kind: hopWater, Dir: -1, Speed: 5.5, Block: 3, Gap: 2, Offset: 5},
			{Kind: hopWater, Dir: 1, Speed: 4.0, Block: 2, Gap: 2, Offset: 1},
			{Kind: hopHome},
		},
	},
}
