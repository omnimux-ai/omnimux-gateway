package research

import (
	"encoding/binary"
	"io"
	"strconv"
	"strings"
)

// WeChatChannelsEncryptedHeadBytes is the fixed prefix length (128 KiB) encrypted
// by WeChat Channels CDN using an ISAAC-64 XOR keystream.
const WeChatChannelsEncryptedHeadBytes int64 = 131072

type isaac64State struct {
	randCnt uint64
	seed    [256]uint64
	mm      [256]uint64
	aa      uint64
	bb      uint64
	cc      uint64
}

func newISAAC64(key uint64) *isaac64State {
	const goldenRatio = uint64(0x9e3779b97f4a7c13)
	s := &isaac64State{randCnt: 255}
	a, b, c, d := goldenRatio, goldenRatio, goldenRatio, goldenRatio
	e, f, g, h := goldenRatio, goldenRatio, goldenRatio, goldenRatio

	s.seed[0] = key
	for range 4 {
		mixISAAC64(&a, &b, &c, &d, &e, &f, &g, &h)
	}
	for i := 0; i < 256; i += 8 {
		a += s.seed[i]
		b += s.seed[i+1]
		c += s.seed[i+2]
		d += s.seed[i+3]
		e += s.seed[i+4]
		f += s.seed[i+5]
		g += s.seed[i+6]
		h += s.seed[i+7]
		mixISAAC64(&a, &b, &c, &d, &e, &f, &g, &h)
		s.mm[i] = a
		s.mm[i+1] = b
		s.mm[i+2] = c
		s.mm[i+3] = d
		s.mm[i+4] = e
		s.mm[i+5] = f
		s.mm[i+6] = g
		s.mm[i+7] = h
	}
	for i := 0; i < 256; i += 8 {
		a += s.mm[i]
		b += s.mm[i+1]
		c += s.mm[i+2]
		d += s.mm[i+3]
		e += s.mm[i+4]
		f += s.mm[i+5]
		g += s.mm[i+6]
		h += s.mm[i+7]
		mixISAAC64(&a, &b, &c, &d, &e, &f, &g, &h)
		s.mm[i] = a
		s.mm[i+1] = b
		s.mm[i+2] = c
		s.mm[i+3] = d
		s.mm[i+4] = e
		s.mm[i+5] = f
		s.mm[i+6] = g
		s.mm[i+7] = h
	}
	s.refill()
	return s
}

func (s *isaac64State) refill() {
	s.cc++
	s.bb += s.cc
	for i := range 256 {
		switch i % 4 {
		case 0:
			s.aa = ^(s.aa ^ (s.aa << 21))
		case 1:
			s.aa ^= s.aa >> 5
		case 2:
			s.aa ^= s.aa << 12
		case 3:
			s.aa ^= s.aa >> 33
		}
		s.aa += s.mm[(i+128)%256]
		x := s.mm[i]
		y := s.mm[(x>>3)%256] + s.aa + s.bb
		s.mm[i] = y
		s.bb = s.mm[(y>>11)%256] + x
		s.seed[i] = s.bb
	}
}

func (s *isaac64State) nextWord() uint64 {
	val := s.seed[s.randCnt]
	if s.randCnt == 0 {
		s.refill()
		s.randCnt = 255
	} else {
		s.randCnt--
	}
	return val
}

func mixISAAC64(a, b, c, d, e, f, g, h *uint64) {
	*a -= *e
	*f ^= *h >> 9
	*h += *a
	*b -= *f
	*g ^= *a << 9
	*a += *b
	*c -= *g
	*h ^= *b >> 23
	*b += *c
	*d -= *h
	*a ^= *c << 15
	*c += *d
	*e -= *a
	*b ^= *d >> 14
	*d += *e
	*f -= *b
	*c ^= *e << 20
	*e += *f
	*g -= *c
	*d ^= *f >> 17
	*f += *g
	*h -= *d
	*e ^= *g << 14
	*g += *h
}

// WeChatChannelsKeystream derives the ISAAC-64 XOR keystream bytes overlapping
// the encrypted 128 KiB prefix starting at startOffset for up to length bytes.
func WeChatChannelsKeystream(key uint64, startOffset, length int64) []byte {
	if startOffset < 0 || length <= 0 || startOffset >= WeChatChannelsEncryptedHeadBytes {
		return nil
	}
	end := min(startOffset+length, WeChatChannelsEncryptedHeadBytes)
	out := make([]byte, end-startOffset)
	state := newISAAC64(key)

	var block [8]byte
	for pos := int64(0); pos < end; pos += 8 {
		binary.BigEndian.PutUint64(block[:], state.nextWord())
		blockEnd := min(pos+8, end)
		if blockEnd <= startOffset {
			continue
		}
		copyStart := max(pos, startOffset)
		copy(out[copyStart-startOffset:blockEnd-startOffset], block[copyStart-pos:blockEnd-pos])
	}
	return out
}

// OffsetDecryptReader decrypts the encrypted 128 KiB head of a WeChat Channels
// video stream starting at an arbitrary byte offset (for full GET and HTTP Range).
type OffsetDecryptReader struct {
	src    io.Reader
	key    []byte
	keyPos int
}

// NewOffsetDecryptReader wraps src to XOR-decrypt bytes within [0, 131072) starting
// at startOffset. Reads entirely past 131072 pass through with zero overhead.
func NewOffsetDecryptReader(src io.Reader, key uint64, startOffset int64) *OffsetDecryptReader {
	if startOffset < 0 {
		startOffset = 0
	}
	var ks []byte
	if key > 0 && startOffset < WeChatChannelsEncryptedHeadBytes {
		ks = WeChatChannelsKeystream(key, startOffset, WeChatChannelsEncryptedHeadBytes-startOffset)
	}
	return &OffsetDecryptReader{
		src: src,
		key: ks,
	}
}

func (r *OffsetDecryptReader) Read(p []byte) (int, error) {
	n, err := r.src.Read(p)
	if n > 0 && r.keyPos < len(r.key) {
		xorLen := min(n, len(r.key)-r.keyPos)
		for i := range xorLen {
			p[i] ^= r.key[r.keyPos+i]
		}
		r.keyPos += xorLen
		if r.keyPos >= len(r.key) {
			r.key = nil
		}
	}
	return n, err
}

// ParseSingleByteRange parses a single HTTP Range header ("bytes=<start>-<end>"
// or "bytes=<start>-"), rejecting multi-range and suffix ranges.
func ParseSingleByteRange(header string) (start, end int64, hasEnd, ok bool) {
	trimmed := strings.TrimSpace(header)
	if len(trimmed) < 7 || len(trimmed) >= 64 || !strings.EqualFold(trimmed[:6], "bytes=") || strings.Contains(trimmed, ",") {
		return 0, 0, false, false
	}
	spec := strings.TrimSpace(trimmed[6:])
	startStr, endStr, hasDash := strings.Cut(spec, "-")
	if !hasDash {
		return 0, 0, false, false
	}
	start, startOK := parseASCIIUint64AsInt64(strings.TrimSpace(startStr))
	if !startOK {
		return 0, 0, false, false
	}
	endStr = strings.TrimSpace(endStr)
	if endStr == "" {
		return start, 0, false, true
	}
	end, endOK := parseASCIIUint64AsInt64(endStr)
	if !endOK || end < start {
		return 0, 0, false, false
	}
	return start, end, true, true
}

// ParseContentRange parses an HTTP Content-Range header (e.g. "bytes 0-99/1000"
// or "bytes 100-199/*") and returns start, end, optional total, and validity.
func ParseContentRange(header string) (start, end, total int64, hasTotal, ok bool) {
	trimmed := strings.TrimSpace(header)
	if len(trimmed) < 7 || !strings.EqualFold(trimmed[:6], "bytes ") {
		return 0, 0, 0, false, false
	}
	rangeAndTotal := strings.TrimSpace(trimmed[6:])
	rangePart, totalPart, hasSlash := strings.Cut(rangeAndTotal, "/")
	if !hasSlash {
		return 0, 0, 0, false, false
	}
	startStr, endStr, hasDash := strings.Cut(strings.TrimSpace(rangePart), "-")
	if !hasDash {
		return 0, 0, 0, false, false
	}
	start, startOK := parseASCIIUint64AsInt64(strings.TrimSpace(startStr))
	if !startOK {
		return 0, 0, 0, false, false
	}
	end, endOK := parseASCIIUint64AsInt64(strings.TrimSpace(endStr))
	if !endOK || end < start {
		return 0, 0, 0, false, false
	}
	totalPart = strings.TrimSpace(totalPart)
	if totalPart != "*" {
		parsedTotal, totalOK := parseASCIIUint64AsInt64(totalPart)
		if !totalOK || parsedTotal <= end {
			return 0, 0, 0, false, false
		}
		return start, end, parsedTotal, true, true
	}
	return start, end, 0, false, true
}

// ParseContentRangeStart parses an HTTP Content-Range header and returns its validated byte start offset.
func ParseContentRangeStart(header string) (int64, bool) {
	start, _, _, _, ok := ParseContentRange(header)
	return start, ok
}

func parseASCIIUint64AsInt64(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < 0 {
		return 0, false
	}
	return v, true
}
