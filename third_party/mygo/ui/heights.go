package ui

import (
	"math/bits"
	"slices"
)

// heightBlock is how many rows' heights a block of rowHeights holds.
const heightBlock = 64

// rowHeights holds the heights measured of a virtual list's rows, in
// blocks of heightBlock rows made as rows are measured, so that its memory
// follows the rows measured rather than the rows, and estimates the others
// as their average. The offset of a row sums the totals of the blocks
// before it, summed in order once they change, and its block's heights.
type rowHeights struct {
	n       int
	reveals []ListReveal
	gap     float64
	// ids are the indexes of the blocks with measured rows, in order.
	ids    []int
	blocks []*heights
	// def is the estimate while no row is measured.
	def float64
	// psum and pcount sum the heights and the counts of measured rows of
	// the blocks before each, up to date unless dirty.
	psum   []float64
	pcount []int
	dirty  bool
}

type heights struct {
	h     [heightBlock]float32
	keys  [heightBlock]any
	known uint64
	sum   float64
	// gen and width stamp per row when its height was measured:
	// items generation and view width. Recorded heights from another
	// epoch still serve top() estimates, but only a current stamp
	// counts as measured.
	gen   [heightBlock]uint32
	width [heightBlock]float32
}

// block returns where block b is or would go among the blocks, and
// whether it is there.
func (hs *rowHeights) block(b int) (int, bool) { return slices.BinarySearch(hs.ids, b) }

func (hs *rowHeights) index() {
	if !hs.dirty && len(hs.psum) == len(hs.blocks)+1 {
		return
	}
	m := len(hs.blocks)
	hs.psum = slices.Grow(hs.psum[:0], m+1)[:m+1]
	hs.pcount = slices.Grow(hs.pcount[:0], m+1)[:m+1]
	hs.psum[0], hs.pcount[0] = 0, 0
	for k, blk := range hs.blocks {
		hs.psum[k+1] = hs.psum[k] + blk.sum
		hs.pcount[k+1] = hs.pcount[k] + bits.OnesCount64(blk.known)
	}
	hs.dirty = false
}

// estimate returns the height of rows not measured.
func (hs *rowHeights) estimate() float64 {
	hs.index()
	if k := hs.pcount[len(hs.blocks)]; k > 0 {
		return hs.psum[len(hs.blocks)] / float64(k)
	}
	return hs.def
}

// localEstimate returns the average height of the measured rows near
// row i (within sixteen blocks either side), or the global estimate
// where none are measured nearby. A walk stepping through a bulk of
// one height reads that bulk's height, not the whole list's average.
func (hs *rowHeights) localEstimate(i int) float64 {
	hs.index()
	b := i / heightBlock
	lo, _ := hs.block(b - 16)
	hi, _ := hs.block(b + 16)
	sum, count := 0.0, 0
	for k := lo; k < hi && k < len(hs.blocks); k++ {
		sum += hs.blocks[k].sum
		count += bits.OnesCount64(hs.blocks[k].known)
	}
	if count > 0 {
		return sum / float64(count)
	}
	return hs.estimate()
}

// knownHeight returns row i's measured height, if it was measured
// under the given items generation and width.
func (hs *rowHeights) knownHeight(i int, gen uint32, width float32) (float64, bool) {
	if k, ok := hs.block(i / heightBlock); ok {
		if blk := hs.blocks[k]; blk.known&(1<<(i%heightBlock)) != 0 && blk.gen[i%heightBlock] == gen && blk.width[i%heightBlock] == width {
			return float64(blk.h[i%heightBlock]), true
		}
	}
	return 0, false
}

// naturalHeight returns the unclipped height of row i, measured or estimated.
func (hs *rowHeights) naturalHeight(i int) float64 {
	if k, ok := hs.block(i / heightBlock); ok {
		if blk := hs.blocks[k]; blk.known&(1<<(i%heightBlock)) != 0 {
			return float64(blk.h[i%heightBlock])
		}
	}
	return hs.estimate()
}

// naturalTop returns how far below the top of row 0 row i starts without reveals,
// with gap between rows.
func (hs *rowHeights) naturalTop(i int, gap float64) float64 {
	i = max(0, min(i, hs.n))
	est := hs.estimate()
	b, j := i/heightBlock, i%heightBlock
	k, ok := hs.block(b)
	y := hs.psum[k] + float64(b*heightBlock-hs.pcount[k])*est
	if ok {
		blk := hs.blocks[k]
		for at := range j {
			if blk.known&(1<<at) != 0 {
				y += float64(blk.h[at])
			} else {
				y += est
			}
		}
	} else {
		y += float64(j) * est
	}
	return y + float64(i)*gap
}

// rowAt returns the row at y below the top of row 0, with its gap.
func (hs *rowHeights) rowAt(y, gap float64) int {
	if hs.n == 0 {
		return 0
	}
	lo, hi := 0, (hs.n-1)/heightBlock
	for lo < hi {
		if mid := (lo + hi + 1) / 2; hs.top(mid*heightBlock, gap) <= y {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	i := lo * heightBlock
	end := min(hs.n, i+heightBlock)
	for at := hs.top(i, gap); i < end-1; i++ {
		if at += hs.step(i, gap); at > y {
			break
		}
	}
	return i
}

// knownFor reports whether row i has a measured height recorded for key.
func (hs *rowHeights) knownFor(i int, key any) bool {
	if i < 0 || i >= hs.n {
		return false
	}
	if k, ok := hs.block(i / heightBlock); ok {
		j := i % heightBlock
		blk := hs.blocks[k]
		return blk.known&(1<<j) != 0 && blk.keys[j] == key
	}
	return false
}

// set records that row i measured h under no epoch: knownHeight
// never trusts it as current (its stamp is a sentinel no generation
// or width reaches in practice).
func (hs *rowHeights) set(i int, h float32) {
	hs.setKeyE(i, h, nil, ^uint32(0), 0)
}

// setKey records that row i with identity key measured h under no epoch.
func (hs *rowHeights) setKey(i int, h float32, key any) {
	hs.setKeyE(i, h, key, ^uint32(0), 0)
}

// setE records that row i measured h under items generation gen at
// view width width.
func (hs *rowHeights) setE(i int, h float32, gen uint32, width float32) {
	hs.setKeyE(i, h, nil, gen, width)
}

// setKeyE records that row i with identity key measured h under items
// generation gen at view width width.
func (hs *rowHeights) setKeyE(i int, h float32, key any, gen uint32, width float32) {
	if i < 0 || i >= hs.n {
		return
	}
	b, j := i/heightBlock, i%heightBlock
	k, ok := hs.block(b)
	if !ok {
		hs.ids = slices.Insert(hs.ids, k, b)
		hs.blocks = slices.Insert(hs.blocks, k, new(heights))
	}
	blk := hs.blocks[k]
	bit := uint64(1) << j
	if blk.known&bit != 0 && blk.h[j] == h && blk.keys[j] == key && blk.gen[j] == gen && blk.width[j] == width {
		return
	}
	blk.known |= bit
	blk.h[j] = h
	blk.keys[j] = key
	blk.gen[j], blk.width[j] = gen, width
	blk.total()
	hs.dirty = true
}

func (blk *heights) total() {
	blk.sum = 0
	for k := range heightBlock {
		if blk.known&(1<<k) != 0 {
			blk.sum += float64(blk.h[k])
		}
	}
}

// resize makes it n rows, forgetting those past them.
func (hs *rowHeights) resize(n int) {
	nb := (n + heightBlock - 1) / heightBlock
	k, _ := hs.block(nb)
	clear(hs.blocks[k:])
	hs.ids, hs.blocks = hs.ids[:k], hs.blocks[:k]
	if k, ok := hs.block(nb - 1); ok && n%heightBlock > 0 {
		blk := hs.blocks[k]
		blk.known &= 1<<(n%heightBlock) - 1
		clear(blk.keys[n%heightBlock:])
		blk.total()
	}
	hs.n = n
	hs.dirty = true
}

// shift moves measured rows by d indexes, dropping those out of [0, n).
func (hs *rowHeights) shift(d int) {
	if d == 0 || len(hs.blocks) == 0 {
		return
	}
	ids, blocks := hs.ids, hs.blocks
	hs.ids, hs.blocks = nil, nil
	hs.dirty = true
	for k, blk := range blocks {
		for at := range heightBlock {
			if blk.known&(1<<at) != 0 {
				hs.setKeyE(ids[k]*heightBlock+at+d, blk.h[at], blk.keys[at], ^uint32(0), 0)
			}
		}
	}
}

// pruneKeys drops measured heights whose recorded key no longer matches keyAt(i).
func (hs *rowHeights) pruneKeys(keyAt func(int) any) {
	if len(hs.blocks) == 0 {
		return
	}
	w := 0
	for k, blk := range hs.blocks {
		base := hs.ids[k] * heightBlock
		changed := false
		for at := range heightBlock {
			bit := uint64(1) << at
			if blk.known&bit == 0 {
				continue
			}
			i := base + at
			if i < 0 || i >= hs.n || blk.keys[at] != keyAt(i) {
				blk.known &^= bit
				blk.keys[at] = nil
				changed = true
			}
		}
		if blk.known == 0 {
			hs.dirty = true
			continue
		}
		if changed {
			blk.total()
			hs.dirty = true
		}
		hs.ids[w] = hs.ids[k]
		hs.blocks[w] = blk
		w++
	}
	clear(hs.blocks[w:])
	hs.ids, hs.blocks = hs.ids[:w], hs.blocks[:w]
}

// clear forgets every height.
func (hs *rowHeights) clear() {
	clear(hs.blocks)
	hs.ids, hs.blocks = hs.ids[:0], hs.blocks[:0]
	hs.dirty = true
}

// measured returns how many blocks hold heights, which tests read to see
// that memory follows the rows measured.
func (hs *rowHeights) measured() int { return len(hs.blocks) }
