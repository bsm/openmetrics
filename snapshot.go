package openmetrics

// snapshot collects the points of one metric family, so they can be written
// after the family lock is released. Its slices are reused between scrapes.
type snapshot struct {
	desc Desc
	mt   MetricType
	pts  []MetricPoint
	lvs  [][]string // label values of each metric ...
	off  []int      // ... and the end of its points in pts
	err  error      // first error from AppendPoints

	sorted bool     // write metrics in a consistent (sorted) order
	ids    []uint64 // scratch space for sorting

	// Callbacks for sync.Map.Range, made once so a scrape does not allocate
	// a closure per family.
	appendFn, collectIDFn func(key, value any) bool
}

func (s *snapshot) Reset(desc Desc, mt MetricType) {
	if s.appendFn == nil {
		s.appendFn = s.appendMetrics
		s.collectIDFn = s.collectID
	}
	*s = snapshot{
		desc:        desc,
		mt:          mt,
		pts:         s.pts[:0],
		lvs:         s.lvs[:0],
		off:         s.off[:0],
		sorted:      s.sorted,
		ids:         s.ids[:0],
		appendFn:    s.appendFn,
		collectIDFn: s.collectIDFn,
	}
}

func (s *snapshot) appendMetrics(_, value any) bool {
	for _, m := range value.([]*metricWithLabels) {
		if s.err = s.Append(m); s.err != nil {
			return false
		}
	}
	return true
}

func (s *snapshot) collectID(key, _ any) bool {
	s.ids = append(s.ids, key.(uint64))
	return true
}

func (s *snapshot) Append(m *metricWithLabels) (err error) {
	// append points, exit early if none collected
	origSize := len(s.pts)
	s.pts, err = m.met.AppendPoints(s.pts, &s.desc)
	if err != nil || len(s.pts) == origSize {
		return
	}

	s.off = append(s.off, len(s.pts))
	s.lvs = append(s.lvs, m.lvs)
	return
}

func (s *snapshot) writeTo(bw *bufferedWriter) {
	if len(s.pts) == 0 {
		return
	}

	s.desc.writeTo(bw, s.mt)

	off := 0
	for i, end := range s.off {
		for ; off < end; off++ {
			bw.writePoint(s.desc.Name, s.desc.Unit, s.desc.Labels, s.lvs[i], &s.pts[off])
		}
	}
}
