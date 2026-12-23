package ffflow

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// track is one stream of a file that is to repeat: when each of its packets
// plays, in ticks, in the order the file has them.
type track struct {
	stream
	base    float64 // The length of a tick, in seconds.
	packets []packet
	// noDTS is true when the file doesn't say when to decode each packet, as a
	// Matroska file doesn't when frames are stored out of order.
	noDTS bool
}

type packet struct {
	pts, dts int64
	duration float64
	size     int
}

// empty reports whether a packet only ends the subtitle before it, as MP4
// files need.
func (t track) empty(p packet) bool { return t.Codec == "mov_text" && p.size <= 2 }

// probeTracks reads when every packet of a file plays. Attached images and
// data tracks aren't included. hidden is true when the file has video frames
// that are not to be shown.
func probeTracks(ctx context.Context, t tools, path string, m media) (tracks []track, hidden bool, err error) {
	byIndex := map[string]*track{}
	for _, s := range m.Streams {
		if s.Type != "video" && s.Type != "audio" && s.Type != "subtitle" || s.image() {
			continue
		}
		base, ok := new(big.Rat).SetString(s.TimeBase)
		if !ok || base.Sign() <= 0 {
			return nil, false, fmt.Errorf("its %s track has no time base", s.Type)
		}
		seconds, _ := base.Float64()
		byIndex[strconv.Itoa(s.Index)] = &track{stream: s, base: seconds}
	}
	untimed := ""
	err = runTool(ctx, "", t.ffprobe, []string{
		"-v", "error", "-show_entries", "packet=stream_index,pts,dts,duration,size,flags",
		"-of", "compact=p=0:nk=1", fileURL(path),
	}, func(line string) {
		// FFprobe can add empty fields and lines.
		fields := strings.Split(line, "|")
		if len(fields) < 6 || byIndex[fields[0]] == nil {
			return
		}
		track := byIndex[fields[0]]
		var p packet
		var err error
		if p.pts, err = strconv.ParseInt(fields[1], 10, 64); err != nil {
			untimed = track.Type
		}
		if p.dts, err = strconv.ParseInt(fields[2], 10, 64); err != nil {
			p.dts, track.noDTS = p.pts, true
		}
		p.duration, _ = strconv.ParseFloat(fields[3], 64)
		p.size, _ = strconv.Atoi(fields[4])
		hidden = hidden || track.Type == "video" && strings.Contains(fields[5], "D")
		track.packets = append(track.packets, p)
	})
	if err == nil && untimed != "" {
		err = fmt.Errorf("its %s track has no usable timing", untimed)
	}
	for _, s := range m.Streams {
		if track := byIndex[strconv.Itoa(s.Index)]; track != nil {
			track.addDurations()
			tracks = append(tracks, *track)
		}
	}
	return tracks, hidden, err
}

// addDurations fills in how long packets last where FFmpeg 5.1 doesn't say it.
func (t *track) addDurations() {
	for i := range len(t.packets) - 1 {
		if p := &t.packets[i]; p.duration <= 0 && !t.noDTS && t.Type == "video" {
			p.duration = float64(t.packets[i+1].dts - p.dts)
		}
	}
}

// play is the part of a file that each play shows, in seconds. It is the
// picture, from its first frame to the end of its last one (DEC-15).
type play struct {
	index         int // The stream that is the picture.
	start, length float64
}

// findPlay finds the picture: the first video track or, in a file without one,
// the first other track.
func findPlay(tracks []track) (play, error) {
	i := slices.IndexFunc(tracks, func(t track) bool { return t.Type == "video" })
	i = max(i, 0)
	if len(tracks) == 0 || len(tracks[i].packets) == 0 {
		return play{}, errors.New("its length can't be determined")
	}
	t := tracks[i]
	first, last, before := t.packets[0].pts, t.packets[0], int64(math.MinInt64)
	for _, p := range t.packets[1:] {
		first = min(first, p.pts)
		if p.pts > last.pts {
			last, before = p, last.pts
		} else if p.pts < last.pts {
			before = max(before, p.pts)
		}
	}
	if t.Type != "video" {
		// What plays before 0 is only there to prepare the decoder.
		first = max(first, 0)
	}
	switch rate, ok := new(big.Rat).SetString(t.FrameRate); {
	case last.duration > 0:
	case before != math.MinInt64:
		last.duration = float64(last.pts - before)
	case ok && rate.Sign() > 0:
		seconds, _ := new(big.Rat).Inv(rate).Float64()
		last.duration = seconds / t.base
	default:
		last.duration = 1 / 25. / t.base
	}
	length := float64(last.pts-first) + last.duration
	// With a varying frame rate and frames stored out of order, that can be the
	// length of another frame. The track's own length is right then, unless it
	// is out of proportion.
	if stated, err := strconv.ParseFloat(t.Duration, 64); err == nil && t.Type == "video" {
		longest := last.duration
		for _, p := range t.packets {
			longest = max(longest, p.duration)
		}
		stated /= t.base
		if shown := stated - float64(last.pts-first); shown > 0.5 && shown < longest+1 {
			length = stated
		}
	}
	p := play{index: t.Index, start: float64(first) * t.base, length: length * t.base}
	if p.length <= 0 {
		return play{}, errors.New("its length can't be determined")
	}
	return p, nil
}

// repeat says how a track repeats. Its packets are numbered from 0 in each
// play.
//
// The packets of sound rarely add up to the length of the picture. When there
// are enough of them to fill it, each play has either keep or keep+1, so that
// they follow one another without a gap or an overlap, and stay within half a
// packet of the picture however often it repeats.
type repeat struct {
	track
	play
	first int  // The first packet that repeats.
	lead  bool // The first play has the packets before it too.
	keep  int  // How many packets every play has.
	// Play k starts at k*step + floor(k*share+0.5)*extra, in ticks. A share
	// of the plays, from 0 to 1, has one packet more, which lasts extra ticks.
	step, extra, share float64
	// lost is how much of the track plays outside the picture, in seconds. It
	// is 0 when nobody would notice.
	lost float64
}

// fullFrames are codecs whose last packet decodes to as much sound as the
// others, also when the file says that it is shorter.
var fullFrames = []string{"aac", "ac3", "eac3", "mp2", "mp3"}

// unnoticed is how much sound can be missing without a word, in seconds.
const unnoticed = 0.05

func newRepeat(t track, p play) repeat {
	r := repeat{track: t, play: p, lead: true, keep: len(t.packets), step: p.length / t.base}
	switch t.Type {
	case "audio":
		r.fitSound()
	case "subtitle":
		for _, s := range t.packets {
			start, end := r.time(float64(s.pts)), r.time(float64(s.pts)+s.duration)
			switch {
			case t.empty(s):
			case start >= p.length || end < 0:
				r.lost = max(r.lost, end-start, unnoticed)
			case max(end-p.length, -start) > unnoticed:
				r.lost = max(r.lost, end-p.length, -start)
			}
		}
	case "video":
		if t.Index == p.index {
			break
		}
		// Another video track must not go on after the next play has started.
		end := p.length
		for _, frame := range t.packets {
			end = min(end, p.length+r.time(float64(frame.pts)))
		}
		for i, frame := range t.packets {
			if r.time(float64(frame.pts)) >= end-1e-6 {
				r.keep = min(r.keep, i)
				r.lost = max(r.lost, r.time(float64(frame.pts)+frame.duration)-p.length)
			}
		}
	}
	return r
}

// time turns ticks of the file into seconds since the picture's start.
func (r *repeat) time(ticks float64) float64 { return ticks*r.base - r.start }

// fitSound chooses the packets of sound that repeat.
func (r *repeat) fitSound() {
	n := len(r.packets)
	if n == 0 {
		return
	}
	starts, ends := r.sound()
	middle := func(i int) float64 { return r.time((starts[i] + ends[i]) / 2) }
	for r.first < n && middle(r.first) < 0 {
		r.first++
	}
	last := r.first
	for last < n && middle(last) < r.length {
		last++
	}
	r.keep = last - r.first

	limit := max(unnoticed, (ends[0]-starts[0])*r.base)
	// What plays before 0 is only there to prepare the decoder.
	if before := r.start - max(starts[0]*r.base, 0); r.first > 0 && before > limit {
		r.lead = false
		r.lost = before
	}
	if after := r.time(ends[n-1]) - r.length; after > limit {
		r.lost += after
	}

	// Sound that starts late leaves a gap at each repeat anyway.
	if r.first == n || r.time(starts[r.first]) > (ends[r.first]-starts[r.first])*r.base {
		return
	}
	from := starts[r.first]
	for i := r.first; i < n; i++ {
		if ends[i]-from < r.step {
			continue
		}
		if short := starts[i] - from; short < r.step {
			r.keep = i - r.first
			r.extra = ends[i] - starts[i]
			r.share = (r.step - short) / r.extra
			r.step = short
		}
		return
	}
}

// sound returns when each packet of sound starts and ends, in ticks. Most
// codecs have packets of one length. Some files round it, to a millisecond in
// a Matroska file, which would add up over many repeats, so it is restored.
func (r *repeat) sound() (starts, ends []float64) {
	n := len(r.packets)
	starts, ends = make([]float64, n), make([]float64, n)
	for i, p := range r.packets {
		starts[i], ends[i] = float64(p.pts), float64(p.pts)+p.duration
	}
	rate, _ := strconv.ParseFloat(r.SampleRate, 64)
	if n < 3 || rate <= 0 {
		return starts, ends
	}
	sample := 1 / rate / r.base
	// Every usual length is a multiple of 32 samples.
	length := math.Round((starts[n-1]-starts[0])/float64(n-1)/sample/32) * 32 * sample
	if length <= 0 {
		return starts, ends
	}
	for i, start := range starts {
		if math.Abs(start-starts[0]-float64(i)*length) > 1.01 {
			return starts, ends
		}
	}
	from := starts[0]
	for i := range starts {
		if i < n-1 || slices.Contains(fullFrames, r.Codec) || math.Abs(ends[i]-starts[i]-length) <= 1 {
			ends[i] = from + float64(i+1)*length
		}
		starts[i] = from + float64(i)*length
	}
	return starts, ends
}

// extras counts the plays before play k that have one packet more. FFmpeg has to
// come to the same number, so the product is rounded by itself, as there.
func (r *repeat) extras(k int) int { return int(math.Floor(float64(float64(k)*r.share) + 0.5)) }

// cut returns the number of packets to read until a time in play k, in
// seconds, and how many of them are in the result.
func (r *repeat) cut(k int, at float64) (read, kept int) {
	last := -1
	offset := (float64(k)*r.step + float64(r.extras(k))*r.extra) * r.base
	for i, p := range r.packets {
		if offset+r.time(float64(p.pts)) < at-1e-9 {
			last = i
		}
	}
	kept = k*r.keep + r.extras(k)
	kept += min(max(last+1-r.first, 0), r.keep+r.extras(k+1)-r.extras(k))
	if r.lead {
		kept += r.first
	}
	return k*len(r.packets) + last + 1, kept
}

// filters returns the bitstream filters that repeat a track for some plays, or
// until target if that isn't 0. They get every packet of every play, whose times
// only have to be right within the play. kept is the number of packets they let
// through, or -1 for subtitles, since FFmpeg can add some that end others.
func (r *repeat) filters(plays int, target float64) (filters string, kept int) {
	f := func(x float64) string { return strconv.FormatFloat(x, 'f', -1, 64) }
	count := len(r.packets)
	k := fmt.Sprintf("floor(N/%d)", count)
	extras := func(k string) string {
		if r.share == 0 {
			return "0"
		}
		return fmt.Sprintf("floor(%s*%s+0.5)", k, f(r.share))
	}
	pts := fmt.Sprintf("if(mod(N,%d),PREV_OUTPTS+PTS-PREV_INPTS,round(%s*%s+%s*%s+%s))",
		count, k, f(r.step), extras(k), f(r.extra), f(float64(r.packets[0].pts)-r.start/r.base))
	dts := pts
	if r.Type == "video" {
		// The times to decode at must increase, and may not come after those
		// to show at.
		if r.noDTS {
			dts += "-" + strconv.FormatInt(r.reordering(), 10)
		} else {
			dts += "+DTS-PTS"
		}
		dts = "max(PREV_OUTDTS+1," + dts + ")"
	}
	filters = fmt.Sprintf("setts=pts='%s':dts='%s'", pts, dts)

	if r.Type == "subtitle" {
		start, end := k+"*"+f(r.step), fmt.Sprintf("(%s+1)*%s", k, f(r.step))
		if target != 0 {
			end = fmt.Sprintf("min(%s,%s)", end, f(target/r.base))
		}
		start, end = "round("+start+")", "round("+end+")"
		// One that isn't shown within the play gets a negative length. Some
		// kinds of subtitles have no length.
		filters += fmt.Sprintf(",setts=ts='max(TS,%s)':duration='if(gt(DURATION,0),"+
			"if(gt(min(PTS+DURATION,%s),max(PTS,%s)),min(PTS+DURATION,%s)-max(PTS,%s),-1),"+
			"if(gte(PTS,%s)*lt(PTS,%s),0,-1))'", start, end, start, end, start, start, end)
		return filters + ",noise=drop='lt(duration,0)'", -1
	}

	read, kept := r.cut(plays-1, math.Inf(1))
	if target != 0 {
		read, kept = r.cut(plays-1, target)
	}
	k = fmt.Sprintf("floor(n/%d)", count)
	i := fmt.Sprintf("mod(n,%d)", count)
	drop := fmt.Sprintf("gte(n,%d)+gte(%s,%d+%s-%s)", read, i, r.first+r.keep, extras("("+k+"+1)"), extras(k))
	if r.first > 0 {
		drop += fmt.Sprintf("+lt(%s,%d)", i, r.first)
		if r.lead {
			drop += fmt.Sprintf("*gte(n,%d)", count)
		}
	}
	return filters + ",noise=drop='" + drop + "'", kept
}

// reordering is how long before it is shown each frame has to be decoded, in
// ticks, so that none is decoded too late.
func (r *repeat) reordering() int64 {
	ahead, delay := int64(math.MinInt64), int64(0)
	for i, p := range r.packets {
		ahead = max(ahead, p.pts-int64(i))
		delay = max(delay, ahead-(p.pts-int64(i)))
	}
	return delay
}

// writeList writes a list for FFmpeg's concat demuxer to a file, which has it
// read input once for each play, always from the first packet to the last.
//
// Its option to loop an input would be simpler, but can skip sound at the start
// when it goes back, and FFmpeg 5.1 can't filter packets after the first play.
func writeList(path, input string, plays int, tracks []track) error {
	// The plays only have to come after one another here.
	seconds := 0.0
	for _, t := range tracks {
		for _, p := range t.packets {
			seconds = max(seconds, math.Abs(float64(p.pts)+p.duration)*t.base)
		}
	}
	entry := fmt.Sprintf("file '%s'\nduration %d\n",
		strings.ReplaceAll(fileURL(input), "'", `'\''`), int(seconds)+2)
	return os.WriteFile(path, []byte("ffconcat version 1.0\n"+strings.Repeat(entry, plays)), 0o600)
}

// singleLine returns a path to a file that has no line break, which a list
// can't hold: its own or that of a link. remove deletes the link.
func singleLine(path string) (single string, remove func(), err error) {
	if !strings.ContainsAny(path, "\r\n") {
		return path, func() {}, nil
	}
	dir, err := os.MkdirTemp("", "ffflow-")
	if err != nil {
		return "", nil, err
	}
	remove = func() { _ = os.RemoveAll(dir) }
	single = filepath.Join(dir, "input")
	if err := os.Symlink(path, single); err != nil {
		remove()
		return "", nil, err
	}
	return single, remove, nil
}
