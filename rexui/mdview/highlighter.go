package mdview

import (
	"bytes"
	"container/list"
	"hash/maphash"
	"slices"
	"sync"
	"sync/atomic"

	"gonativeui/core"
	"gonativeui/highlight"
	"gonativeui/platform"
	"gonativeui/ui"
)

const (
	maxEntries       = 512
	maxTokenBytes    = 16 << 20
	maxQueuedBytes   = 16 << 20
	maxHighlightJobs = 64
	maxScratchTokens = 16 << 10 // 192 KiB kept by a worker
)

// Workers own only jobs and a small mailbox, never the view containing the
// highlighter. Two workers serve all windows; admission bounds copied input.
type highlightPool struct {
	sim     *core.Parker
	stopped chan struct{}
	mu      sync.Mutex
	cond    *sync.Cond
	once    sync.Once
	jobs    [maxHighlightJobs]*hlJob
	bytes   int
	refused bool
	next    int
}

var codeWorkers highlightPool

type hlMailbox struct {
	mu       sync.Mutex
	pending  atomic.Int32
	closed   bool
	bytes    int
	notified bool
	wake     func()
}

type hlJob struct {
	mail      *hlMailbox
	e         *hlEntry
	src       []byte
	lang      highlight.Lang
	cancelled atomic.Bool
	counted   atomic.Bool
}

type hlEntry struct {
	toks  []highlight.Token
	ready atomic.Bool
	seen  uint32
	size  int
	refs  int
	job   *hlJob
	hash  uint64
	use   *list.Element // in highlighter.sources
	gone  bool          // dropped: aliases may still name it, without tokens
}

type hlAlias struct {
	last, want *hlEntry
	seen       uint32
	key        ui.Key
	use        *list.Element // in highlighter.blocks
}

type highlighter struct {
	byHash  map[uint64]*hlEntry
	byBlock map[ui.Key]*hlAlias
	// The entries of the maps, the least lately used first: a full map gives
	// one up for every new block that scrolls into view. (Lists of their own,
	// not in here: a queued job's entry points to its list, and must not keep a
	// discarded view.)
	sources, blocks *list.List
	seed            maphash.Seed
	mail            *hlMailbox
	pool            *highlightPool
	closed          bool
	frame           uint32
	ack             bool
	sim             bool
}

func (p *highlightPool) start() {
	p.once.Do(func() {
		p.cond = sync.NewCond(&p.mu)
		if core.SimulationForTesting() != nil {
			p.sim = core.NewParker()
			p.sim.BindSimWorkerForTesting()
			p.stopped = make(chan struct{})
			go p.worker()
			return
		}
		for range 2 {
			go p.worker()
		}
	})
}

// submit reserves both a slot and bytes before copying the source.
func (p *highlightPool) submit(m *hlMailbox, lang highlight.Lang, src []byte) *hlEntry {
	p.start()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.bytes+len(src) > maxQueuedBytes {
		p.refused = true
		return nil
	}
	for i, j := range p.jobs {
		if j != nil {
			continue
		}
		e := &hlEntry{}
		j = &hlJob{mail: m, e: e, lang: lang, src: bytes.Clone(src)}
		j.counted.Store(true)
		m.pending.Add(1)
		p.bytes += len(src)
		e.job = j
		p.jobs[i] = j
		if p.sim != nil {
			p.sim.Unpark()
		} else {
			p.cond.Signal()
		}
		return e
	}
	p.refused = true
	return nil
}

func (j *hlJob) finish() {
	if j.counted.Swap(false) {
		j.mail.pending.Add(-1)
	}
}

func (p *highlightPool) cancel(j *hlJob) {
	if j == nil {
		return
	}
	j.mail.mu.Lock()
	j.cancelled.Store(true)
	j.finish()
	j.mail.mu.Unlock()
	p.mu.Lock()
	for i, queued := range p.jobs {
		if queued == j {
			p.jobs[i] = nil
			p.bytes -= len(j.src)
			j.src = nil
			break
		}
	}
	wake := p.refused
	p.refused = false
	p.mu.Unlock()
	if wake {
		platform.Wake()
	}
}

func (p *highlightPool) worker() {
	if p.sim != nil {
		defer close(p.stopped)
		defer p.sim.RecoverSimWorker()
		if !p.sim.StartSimWorker() {
			return
		}
	}
	var scratch []highlight.Token // grown once, not per block
	for {
		p.mu.Lock()
		var j *hlJob
		for j == nil {
			for n := range len(p.jobs) {
				i := (p.next + n) % len(p.jobs)
				if queued := p.jobs[i]; queued != nil {
					j, p.jobs[i] = queued, nil
					p.next = (i + 1) % len(p.jobs)
					break
				}
			}
			if j == nil {
				if p.sim != nil {
					p.mu.Unlock()
					ok := p.sim.Park()
					p.mu.Lock()
					if !ok {
						p.mu.Unlock()
						return
					}
				} else {
					p.cond.Wait()
				}
			}
		}
		p.mu.Unlock()
		var toks []highlight.Token
		if !j.cancelled.Load() {
			scratch = highlight.Tokens(j.lang, j.src, scratch[:0])
			toks = slices.Clone(scratch)
			if cap(scratch) > maxScratchTokens {
				scratch = nil
			}
		}
		p.complete(j, toks)
	}
}

func (p *highlightPool) complete(j *hlJob, toks []highlight.Token) {
	p.mu.Lock()
	p.bytes -= len(j.src)
	j.src = nil
	wake := p.refused
	p.refused = false
	p.mu.Unlock()
	if wake {
		platform.Wake()
	}
	m := j.mail
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.closed && !j.cancelled.Load() {
		n := cap(toks) * 12
		if m.bytes+n <= maxTokenBytes {
			j.e.toks, j.e.size = toks, n
			m.bytes += n
		}
		j.e.ready.Store(true)
		j.finish()
		if !m.notified {
			m.notified = true
			m.wake()
		}
	} else {
		j.finish()
	}
}

func (h *highlighter) init() {
	if h.byHash != nil {
		return
	}
	if h.pool == nil {
		h.pool = &codeWorkers
		if core.SimulationForTesting() != nil {
			h.pool = new(highlightPool)
			h.sim = true
		}
	}
	h.byHash = make(map[uint64]*hlEntry)
	h.byBlock = make(map[ui.Key]*hlAlias)
	h.sources, h.blocks = list.New(), list.New()
	h.seed = maphash.MakeSeed()
	h.mail = &hlMailbox{wake: platform.Wake}
}

// drop forgets source e, cancelling its job if it has not run.
func (h *highlighter) drop(e *hlEntry) {
	if e.gone {
		return
	}
	e.gone = true
	h.pool.cancel(e.job)
	h.mail.mu.Lock()
	h.mail.bytes -= e.size
	e.size, e.toks = 0, nil
	h.mail.mu.Unlock()
	delete(h.byHash, e.hash)
	h.sources.Remove(e.use)
}

// release ends block a's claim on the source it waits for; nobody else waiting
// cancels it.
func (h *highlighter) release(a *hlAlias) {
	e := a.want
	a.want = nil
	if e == nil || e.gone {
		return
	}
	if e.refs--; e.refs == 0 && !e.ready.Load() {
		h.drop(e)
	}
}

func (h *highlighter) removeBlock(a *hlAlias) {
	delete(h.byBlock, a.key)
	h.blocks.Remove(a.use)
	h.release(a)
}

// forget ages aliases by their own use, independently of shared content.
func (h *highlighter) forget(frame uint32) {
	for el := h.blocks.Front(); el != nil; el = h.blocks.Front() {
		a := el.Value.(*hlAlias)
		if frame-a.seen <= 120 {
			break
		}
		h.removeBlock(a)
	}
	for el := h.sources.Front(); el != nil; el = h.sources.Front() {
		e := el.Value.(*hlEntry)
		if frame-e.seen <= 120 {
			break
		}
		h.drop(e)
	}
}

func (h *highlighter) tokens(c *ui.Context, key ui.Key, lang highlight.Lang, src []byte) []highlight.Token {
	if h.closed {
		return nil
	}
	if lang == highlight.Plain || len(src) == 0 || len(src) > highlight.MaxSource {
		if a := h.byBlock[key]; a != nil {
			h.removeBlock(a)
		}
		return nil
	}
	h.init()
	frame := c.Frame()
	if !h.ack || h.frame != frame {
		h.frame, h.ack = frame, true
		h.mail.mu.Lock()
		h.mail.notified = false
		h.mail.mu.Unlock()
	}
	a := h.byBlock[key]
	if a == nil {
		if len(h.byBlock) >= maxEntries {
			h.forget(frame)
			if len(h.byBlock) >= maxEntries {
				h.removeBlock(h.blocks.Front().Value.(*hlAlias))
			}
		}
		a = &hlAlias{key: key}
		a.use = h.blocks.PushBack(a)
		h.byBlock[key] = a
	}
	a.seen = frame
	h.blocks.MoveToBack(a.use)
	hash := maphash.Bytes(h.seed, src) ^ uint64(lang)*0x9E3779B97F4A7C15
	if h.sim {
		hash = 14695981039346656037
		for _, b := range src {
			hash = (hash ^ uint64(b)) * 1099511628211
		}
		hash ^= uint64(lang) * 0x9E3779B97F4A7C15
	}
	e := h.byHash[hash]
	if a.want != e || e == nil {
		h.release(a)
		if e == nil {
			if len(h.byHash) >= maxEntries {
				h.forget(frame)
				if len(h.byHash) >= maxEntries {
					h.drop(h.sources.Front().Value.(*hlEntry))
				}
			}
			// Failed admission has no entry or source allocation.
			e = h.pool.submit(h.mail, lang, src)
			if e != nil {
				e.hash, e.seen = hash, frame
				e.use = h.sources.PushBack(e)
				h.byHash[hash] = e
			}
		}
		if e != nil {
			a.want = e
			e.refs++
		}
	}
	if e != nil {
		e.seen = frame
		h.sources.MoveToBack(e.use)
		if e.ready.Load() {
			a.last = e
		}
	}
	if a.last != nil {
		return clipTokens(a.last.toks, uint32(len(src)))
	}
	return nil
}

func (h *highlighter) close() {
	if h.closed {
		return
	}
	h.closed = true
	if h.mail != nil {
		h.mail.mu.Lock()
		h.mail.closed = true
		h.mail.mu.Unlock()
		for _, e := range h.byHash {
			h.drop(e)
		}
	}
	h.byHash, h.byBlock = nil, nil
	h.sources, h.blocks = nil, nil
	if h.pool != nil && h.pool.sim != nil {
		h.pool.sim.Close()
		<-h.pool.stopped
	}
}

// clipTokens is toks without what lies past n bytes.
func clipTokens(toks []highlight.Token, n uint32) []highlight.Token {
	for len(toks) > 0 && toks[len(toks)-1].Off+toks[len(toks)-1].Len > n {
		toks = toks[:len(toks)-1]
	}
	return toks
}
