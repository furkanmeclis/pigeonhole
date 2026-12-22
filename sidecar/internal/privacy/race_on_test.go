//go:build race

package privacy

// The race detector instruments every memory access and makes the matcher 10-20 times
// slower on shared CI runners, so under -race the time limit only catches super-linear
// blow-ups; the 200 ms limit applies to normal test runs.
const raceSlowdown = 20
