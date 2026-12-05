package route

import (
	"mime"
	"strconv"
	"strings"
)

type mediaRange struct {
	media   string
	params  map[string]string
	quality float64
}

// Negotiate selects an offered content type from Accept, honoring quality,
// specificity and exclusions. Empty Accept uses the first offer. It returns
// an empty string when none is acceptable and adds Vary: Accept.
// Offers may use MIME types or Context.Type aliases; the original offer is returned.
func (ctx *Context) Negotiate(offers ...string) string {
	ctx.varyAccept()
	accept := strings.TrimSpace(strings.Join(ctx.Request().Header.Values("Accept"), ","))
	if accept == "" {
		if len(offers) > 0 {
			return offers[0]
		}
		return ""
	}
	ranges := parseMediaRanges(accept)
	selected, bestQuality := "", 0.0
	bestSpecificity, bestParams := -1, -1
	for _, offer := range offers {
		media, params, err := mime.ParseMediaType(resolveContentType(offer))
		if err != nil {
			continue
		}
		quality, specificity, parameters := 0.0, -1, -1
		for _, item := range ranges {
			score := mediaSpecificity(item, media, params)
			if score < 0 {
				continue
			}
			if score > specificity ||
				(score == specificity && len(item.params) > parameters) ||
				(score == specificity && len(item.params) == parameters && item.quality > quality) {
				quality, specificity, parameters = item.quality, score, len(item.params)
			}
		}
		if quality > bestQuality || (quality > 0 && quality == bestQuality && (specificity > bestSpecificity || (specificity == bestSpecificity && parameters > bestParams))) {
			selected, bestQuality, bestSpecificity, bestParams = offer, quality, specificity, parameters
		}
	}
	return selected
}

func parseMediaRanges(value string) []mediaRange {
	items := make([]mediaRange, 0)
	for _, part := range splitMediaRanges(value) {
		media, params, err := mime.ParseMediaType(strings.TrimSpace(part))
		if err != nil {
			continue
		}
		quality := 1.0
		if raw, ok := params["q"]; ok {
			quality, err = strconv.ParseFloat(raw, 64)
			if err != nil || !(quality >= 0 && quality <= 1) {
				continue
			}
			delete(params, "q")
		}
		items = append(items, mediaRange{media: media, params: params, quality: quality})
	}
	return items
}

func splitMediaRanges(value string) []string {
	start, quoted, escaped := 0, false, false
	items := make([]string, 0)
	for index, char := range value {
		if escaped {
			escaped = false
			continue
		}
		if char == '\\' && quoted {
			escaped = true
			continue
		}
		if char == '"' {
			quoted = !quoted
		}
		if char == ',' && !quoted {
			items = append(items, value[start:index])
			start = index + 1
		}
	}
	return append(items, value[start:])
}

func mediaSpecificity(item mediaRange, media string, params map[string]string) int {
	specificity := 2
	if item.media == "*/*" {
		specificity = 0
	} else if strings.HasSuffix(item.media, "/*") && strings.HasPrefix(media, strings.TrimSuffix(item.media, "*")) {
		specificity = 1
	} else if item.media != media {
		return -1
	}
	for name, value := range item.params {
		actual, ok := params[name]
		if !ok || (actual != value && !(name == "charset" && strings.EqualFold(actual, value))) {
			return -1
		}
	}
	return specificity
}

func (ctx *Context) varyAccept() {
	header := ctx.Response().Header()
	values := header.Values("Vary")
	for _, value := range values {
		for _, name := range strings.Split(value, ",") {
			if name = strings.TrimSpace(name); name == "*" || strings.EqualFold(name, "Accept") {
				return
			}
		}
	}
	values = append(values, "Accept")
	header.Set("Vary", strings.Join(values, ", "))
}
