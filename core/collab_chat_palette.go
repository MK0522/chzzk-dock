package core

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// A palette belongs to one view, under its view lock. Empty views allocate no cache.
type collabChatPalette struct {
	values map[collabPaletteKey]string
	keys   []collabPaletteKey
	next   int
}

type collabPaletteKey struct{ ink, tint string }

const collabPaletteLimit = 512

func (p *collabChatPalette) reset() { *p = collabChatPalette{} }

func (p *collabChatPalette) background(ink, tint string) string {
	key := collabPaletteKey{ink, tint}
	if css, ok := p.values[key]; ok {
		return css
	}
	fill, ok := collabPaletteRGB(ink)
	if !ok || !collabPaletteVisible(ink) {
		fill = collabRGB{237, 242, 244}
	}
	// setNickname paints every visible source color as an opaque RGB; fully
	// transparent or unsupported paint falls back to the standard ink above.
	css := collabPaletteChip(fill, tint)
	if p.values == nil {
		p.values = make(map[collabPaletteKey]string)
	}
	if len(p.keys) == collabPaletteLimit {
		delete(p.values, p.keys[p.next])
		p.keys[p.next] = key
		p.next = (p.next + 1) % collabPaletteLimit
	} else {
		p.keys = append(p.keys, key)
	}
	p.values[key] = css
	return css
}

type collabRGB [3]float64

var (
	collabPaletteRGBPattern   = regexp.MustCompile(`(?i)^rgba?\(\s*(\d+(?:\.\d+)?)\s*(?:,\s*|\s+)(\d+(?:\.\d+)?)\s*(?:,\s*|\s+)(\d+(?:\.\d+)?)(?:\s*[,/]\s*[\d.%]+)?\s*\)$`)
	collabPaletteAlphaPattern = regexp.MustCompile(`[,/]\s*(\d*\.?\d+)(%?)\s*\)$`)
)

func collabPaletteRGB(s string) (collabRGB, bool) {
	if len(s) == 7 && s[0] == '#' {
		n, err := strconv.ParseUint(s[1:], 16, 24)
		if err == nil {
			return collabRGB{float64(n >> 16), float64(n >> 8 & 255), float64(n & 255)}, true
		}
	}
	m := collabPaletteRGBPattern.FindStringSubmatch(s)
	if m == nil {
		return collabRGB{}, false
	}
	var c collabRGB
	for i := range c {
		c[i], _ = strconv.ParseFloat(m[i+1], 64)
	}
	return c, true
}

func collabPaletteVisible(s string) bool {
	if !strings.Contains(s, "/") && !strings.HasPrefix(s, "rgba(") {
		return true
	}
	m := collabPaletteAlphaPattern.FindStringSubmatch(s)
	if m == nil {
		return true
	}
	a, _ := strconv.ParseFloat(m[1], 64)
	return a > 0
}

func (c collabRGB) hue() (float64, bool) {
	r, g, b := c[0], c[1], c[2]
	high, low := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	delta := high - low
	if delta < 12 {
		return 0, false
	}
	var sector float64
	switch high {
	case r:
		sector = (g - b) / delta
	case g:
		sector = (b-r)/delta + 2
	default:
		sector = (r-g)/delta + 4
	}
	return math.Mod(sector*60+360, 360), true
}

func collabPaletteHSL(h, s, l float64) collabRGB {
	k := h / 60
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(k, 2)-1))
	m := l - c/2
	var p collabRGB
	switch {
	case k < 1:
		p = collabRGB{c, x, 0}
	case k < 2:
		p = collabRGB{x, c, 0}
	case k < 3:
		p = collabRGB{0, c, x}
	case k < 4:
		p = collabRGB{0, x, c}
	case k < 5:
		p = collabRGB{x, 0, c}
	default:
		p = collabRGB{c, 0, x}
	}
	for i := range p {
		p[i] = math.Round((p[i] + m) * 255)
	}
	return p
}

func collabPaletteLinear(x float64) float64 {
	f := math.Min(255, x) / 255
	if f <= .04045 {
		return f / 12.92
	}
	return math.Pow((f+.055)/1.055, 2.4)
}

var collabPaletteLuma = func() [256]float64 {
	var lut [256]float64
	for i := range lut {
		lut[i] = collabPaletteLinear(float64(i))
	}
	return lut
}()

func collabPaletteLinearCached(x float64) float64 {
	if x >= 0 && x <= 255 && x == math.Trunc(x) {
		return collabPaletteLuma[int(x)]
	}
	return collabPaletteLinear(x)
}

func (c collabRGB) luma() float64 {
	return .2126*collabPaletteLinearCached(c[0]) + .7152*collabPaletteLinearCached(c[1]) + .0722*collabPaletteLinearCached(c[2])
}

func (c collabRGB) css() string {
	return "rgb(" + strconv.Itoa(int(c[0])) + ", " + strconv.Itoa(int(c[1])) + ", " + strconv.Itoa(int(c[2])) + ")"
}

func collabPaletteRatio(a, b float64) float64 {
	if a > b {
		return (a + .05) / (b + .05)
	}
	return (b + .05) / (a + .05)
}

func collabPaletteChip(fill collabRGB, tint string) string {
	hue, colored := fill.hue()
	if colored {
		hue = math.Mod(hue+180, 360)
	} else {
		hue = 225
		if t, ok := collabPaletteRGB(tint); ok {
			if h, ok := t.hue(); ok {
				hue = h
			}
		}
	}
	fore := fill.luma()
	against := func(bg collabRGB) float64 { return collabPaletteRatio(fore, bg.luma()) }
	black, white := collabRGB{}, collabRGB{255, 255, 255}
	darkWins := against(black) >= against(white)
	bestCost := math.Inf(1)
	var best collabRGB
	scan := func(offsets []float64, minChroma float64) bool {
		for _, off := range offsets {
			h := math.Mod(hue+off+360, 360)
			for _, s := range [...]float64{.84, 1, .68} {
				for step := 2; step < 100; step += 2 {
					l := float64(step) / 100
					bg := collabPaletteHSL(h, s, l)
					max, min := math.Max(bg[0], math.Max(bg[1], bg[2])), math.Min(bg[0], math.Min(bg[1], bg[2]))
					if max-min < minChroma {
						continue
					}
					ratio := against(bg)
					if ratio < 4.5 {
						continue
					}
					cost := math.Min(math.Abs(l-.28), math.Abs(l-.72))
					if ratio < 4.7 {
						cost += .04
					}
					if darkWins != (l < .5) {
						cost += .05
					}
					cost += math.Abs(off) / 220
					cost += math.Abs(.84-s) * .16
					if cost < bestCost {
						best, bestCost = bg, cost
					}
				}
			}
		}
		return !math.IsInf(bestCost, 1)
	}
	offsets := [...]float64{0, 18, -18, 40, -40, 65, -65, 90, -90, 120, -120, 150, -150, 180}
	if scan(offsets[:1], 80) || scan(offsets[:], 80) || scan(offsets[:], 6) {
		return best.css()
	}
	// Under opaque ink, the RGB-cube search's two maximum contrasts are
	// at the darkest/lightest chromatic chip. Moving blue by 6 incurs the
	// smallest luminance change (its weight is lowest). Check dark first
	// to preserve the original tie break.
	low, high := collabRGB{0, 0, 6}, collabRGB{255, 255, 249}
	rl, rh := against(low), against(high)
	if rl >= 4.5 && rl >= rh {
		return low.css()
	}
	if rh >= 4.5 {
		return high.css()
	}
	if darkWins {
		return "#000"
	}
	return "#fff"
}
