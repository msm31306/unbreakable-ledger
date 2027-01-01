package sim

// random is a small random number generator (SplitMix64). The project has its
// own because Go's library may change its sequence between versions, and then an
// old seed would no longer replay the same run.
type random struct{ state uint64 }

func newRandom(seed uint64) *random { return &random{state: seed} }

func (r *random) next() uint64 {
	r.state += 0x9E3779B97F4A7C15
	z := r.state
	z = (z ^ (z >> 30)) * 0xBF58476D1CE4E5B9
	z = (z ^ (z >> 27)) * 0x94D049BB133111EB
	return z ^ (z >> 31)
}

// between returns a number from low to high, both included.
func (r *random) between(low, high int) int {
	return low + int(r.next()%uint64(high-low+1))
}

// percent is true that many times out of 100, on average.
func (r *random) percent(p int) bool { return r.between(1, 100) <= p }
