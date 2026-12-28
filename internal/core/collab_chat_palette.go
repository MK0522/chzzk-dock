package core

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Dark-theme values from the public CHZZK chat's CD palette and its
// /service/v2/nickname/color/codes catalogue. No network hop per message.
type collabViewerPaint struct{ start, end, highlight string }

var collabViewerColors = map[string]collabViewerPaint{
	"CD001": {"#EEA05D", "", ""},
	"CD002": {"#EAA35F", "", ""},
	"CD003": {"#E98158", "", ""},
	"CD004": {"#E97F58", "", ""},
	"CD005": {"#E76D53", "", ""},
	"CD006": {"#E66D5F", "", ""},
	"CD007": {"#E16490", "", ""},
	"CD008": {"#E481AE", "", ""},
	"CD009": {"#E481AE", "", ""},
	"CD010": {"#D25FAC", "", ""},
	"CD011": {"#D263AE", "", ""},
	"CD012": {"#D66CB4", "", ""},
	"CD013": {"#D071B6", "", ""},
	"CD014": {"#AF71B5", "", ""},
	"CD015": {"#A96BB2", "", ""},
	"CD016": {"#905FAA", "", ""},
	"CD017": {"#B38BC2", "", ""},
	"CD018": {"#9D78B8", "", ""},
	"CD019": {"#8D7AB8", "", ""},
	"CD020": {"#7F68AE", "", ""},
	"CD021": {"#9F99C8", "", ""},
	"CD022": {"#717DC6", "", ""},
	"CD023": {"#7E8BC2", "", ""},
	"CD024": {"#5A90C0", "", ""},
	"CD025": {"#628DCC", "", ""},
	"CD026": {"#81A1CA", "", ""},
	"CD027": {"#ADD2DE", "", ""},
	"CD028": {"#83C5D6", "", ""},
	"CD029": {"#8BC8CB", "", ""},
	"CD030": {"#91CBC6", "", ""},
	"CD031": {"#83C3BB", "", ""},
	"CD032": {"#7DBFB2", "", ""},
	"CD033": {"#AAD6C2", "", ""},
	"CD034": {"#84C194", "", ""},
	"CD035": {"#92C896", "", ""},
	"CD036": {"#94C994", "", ""},
	"CD037": {"#9FCE8E", "", ""},
	"CD038": {"#A6D293", "", ""},
	"CD039": {"#ABD373", "", ""},
	"CD040": {"#BFDE73", "", ""},
	"CC001": {"#E2BE61", "", ""},
	"CC002": {"#ECA843", "", ""},
	"CC003": {"#EC8A43", "", ""},
	"CC004": {"#EA723D", "", ""},
	"CC005": {"#E56B79", "", ""},
	"CC006": {"#E68199", "", ""},
	"CC007": {"#E16CB5", "", ""},
	"CC008": {"#BC7ACC", "", ""},
	"CC009": {"#A983E7", "", ""},
	"CC010": {"#8B89E1", "", ""},
	"CC011": {"#7194EE", "", ""},
	"CC012": {"#7994D0", "", ""},
	"CC013": {"#71AAED", "", ""},
	"CC014": {"#5FB7E8", "", ""},
	"CC015": {"#80BDD3", "", ""},
	"CC016": {"#80D3CE", "", ""},
	"CC017": {"#99D3BA", "", ""},
	"CC018": {"#94D59A", "", ""},
	"CC019": {"#BBE69A", "", ""},
	"CC020": {"#CCE57D", "", ""},
	"SG001": {"#F3E659", "#FE7A86", ""},
	"SG002": {"#EEEC69", "#24D881", ""},
	"SG003": {"#6BE5AA", "#5DA8EC", ""},
	"SG004": {"#5DA8EC", "#D581FF", ""},
	"SG005": {"#D581FF", "#FF8183", ""},
	"SH001": {"#C9CEDC", "", "#501916"},
	"SH002": {"#C9CEDC", "", "#473508"},
	"SH003": {"#C9CEDC", "", "#11411B"},
	"SH004": {"#C9CEDC", "", "#0A305D"},
	"SH005": {"#C9CEDC", "", "#3E1252"},
	"SS001": {"#000000", "", ""},
}

var collabInkValues = regexp.MustCompile(`^rgba?\(\s*(\d{1,3})\s*,\s*(\d{1,3})\s*,\s*(\d{1,3})(?:\s*,\s*[\d.]+)?\s*\)$`)

// Use a black chip with white ink only for unreadably dark source colors;
// ordinary nicknames must not inherit the channel's tint.
func collabNicknamePaint(start, end, highlight string) (string, string, string) {
	dark := func(color string) bool {
		var r, g, b int
		if collabChatColor.MatchString(color) {
			n, _ := strconv.ParseUint(color[1:], 16, 24)
			r, g, b = int(n>>16), int(n>>8&255), int(n&255)
		} else if m := collabInkValues.FindStringSubmatch(color); m != nil {
			r, _ = strconv.Atoi(m[1])
			g, _ = strconv.Atoi(m[2])
			b, _ = strconv.Atoi(m[3])
		} else {
			return false
		}
		linear := func(x int) float64 {
			v := math.Min(255, float64(x)) / 255
			if v <= .04045 {
				return v / 12.92
			}
			return math.Pow((v+.055)/1.055, 2.4)
		}
		return .2126*linear(r)+.7152*linear(g)+.0722*linear(b) < .075
	}
	if dark(start) && (end == "" || dark(end)) {
		return "rgb(255,255,255)", "", "#000000"
	}
	if strings.HasPrefix(highlight, "#") {
		return start, end, highlight
	}
	return start, end, "transparent"
}
