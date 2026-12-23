package main

import "strings"

// Adapted from the MIT-licensed workbuddy2api-panel project
// (https://github.com/misakano7545/workbuddy2api-panel). See NOTICE.md.

// Inline think tags of the form <think:SUF>...</think:SUF> can leak into content
// when an upstream reasoning parser misses the checkpoint token suffix.
const (
	thinkOpenTag  = "<think:"
	thinkCloseTag = "</think:"
)

// thinkTag lifts inline think tags at the very start of content into reasoning.
// Partial tags are held across chunks and released by Flush at end of stream.
type thinkTag struct {
	decided bool
	on      bool
	inTag   bool
	flushed bool
	pend    string
}

func (t *thinkTag) passThrough() bool {
	return t.decided && !t.on && t.pend == ""
}

func (t *thinkTag) Feed(s string) (think, body string) {
	if s == "" || t.flushed {
		return "", ""
	}
	t.pend += s
	if !t.decided {
		if len(t.pend) < len(thinkOpenTag) && strings.HasPrefix(thinkOpenTag, t.pend) {
			return "", ""
		}
		t.decided = true
		if t.on = strings.HasPrefix(t.pend, thinkOpenTag); !t.on {
			out := t.pend
			t.pend = ""
			return "", out
		}
	}
	return t.scan(false)
}

func (t *thinkTag) Flush() (think, body string) {
	if t.flushed {
		return "", ""
	}
	t.flushed = true
	if !t.decided {
		t.decided = true
		if t.on = strings.HasPrefix(t.pend, thinkOpenTag); !t.on {
			out := t.pend
			t.pend = ""
			return "", out
		}
	}
	return t.scan(true)
}

func (t *thinkTag) scan(flush bool) (think, body string) {
	var tb, bb strings.Builder
	emit := func(s string) {
		if s == "" {
			return
		}
		if t.inTag {
			tb.WriteString(s)
		} else {
			bb.WriteString(s)
		}
	}
	for {
		p := t.pend
		idx, closing := -1, false
		for _, m := range []struct {
			tag     string
			closing bool
		}{{thinkOpenTag, false}, {thinkCloseTag, true}} {
			if k := strings.Index(p, m.tag); k >= 0 && (idx < 0 || k < idx) {
				idx, closing = k, m.closing
			}
		}
		if idx < 0 {
			keep := 0
			if !flush {
				for n := min(len(p), len(thinkCloseTag)-1); n > 0; n-- {
					tail := p[len(p)-n:]
					if strings.HasPrefix(thinkCloseTag, tail) || strings.HasPrefix(thinkOpenTag, tail) {
						keep = n
						break
					}
				}
			}
			emit(p[:len(p)-keep])
			t.pend = p[len(p)-keep:]
			return tb.String(), bb.String()
		}
		emit(p[:idx])
		rest := p[idx:]
		gt := strings.IndexByte(rest, '>')
		if gt < 0 {
			if flush {
				emit(rest)
				t.pend = ""
			} else {
				t.pend = rest
			}
			return tb.String(), bb.String()
		}
		t.pend = rest[gt+1:]
		t.inTag = !closing
	}
}

func splitThinkTags(s string) (think, body string) {
	var t thinkTag
	a, b := t.Feed(s)
	c, d := t.Flush()
	return a + c, b + d
}
