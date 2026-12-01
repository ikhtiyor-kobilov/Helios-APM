package rum

import (
	"regexp"
	"strings"
)

// UserAgent is what a User-Agent header says about the browser it came from.
type UserAgent struct {
	Browser        string
	BrowserVersion string
	OS             string
	OSVersion      string
	// DeviceType is desktop, mobile, tablet or bot.
	DeviceType string
}

// browserRules are tried in order. Order matters: every Chromium browser also
// says "Chrome/", and Chrome also says "Safari/", so the specific ones come
// first. Only the major version is kept: a minor version splits a breakdown
// into rows nobody reads.
var browserRules = []struct {
	name    string
	pattern *regexp.Regexp
}{
	{"Edge", regexp.MustCompile(`Edg(?:e|A|iOS)?/(\d+)`)},
	{"Opera", regexp.MustCompile(`(?:OPR|OPiOS)/(\d+)`)},
	{"Yandex", regexp.MustCompile(`YaBrowser/(\d+)`)},
	{"Samsung Internet", regexp.MustCompile(`SamsungBrowser/(\d+)`)},
	{"Firefox", regexp.MustCompile(`(?:Firefox|FxiOS)/(\d+)`)},
	{"Chrome", regexp.MustCompile(`(?:Chrome|CriOS)/(\d+)`)},
	{"Safari", regexp.MustCompile(`Version/(\d+)[.\d]* (?:Mobile/\S+ )?Safari/`)},
}

var (
	windowsVersion = regexp.MustCompile(`Windows NT (\d+\.\d+)`)
	androidVersion = regexp.MustCompile(`Android (\d+)`)
	iosVersion     = regexp.MustCompile(`(?:iPhone|CPU) OS (\d+)`)
	macVersion     = regexp.MustCompile(`Mac OS X (\d+)[_.](\d+)`)
	botPattern     = regexp.MustCompile(`(?i)bot|crawler|spider|headless|lighthouse|pingdom|uptime`)
)

// ParseUserAgent reads the common browsers and systems. An agent it does not
// know is reported with empty names, not guessed.
func ParseUserAgent(ua string) UserAgent {
	var out UserAgent
	if ua == "" {
		return out
	}
	for _, rule := range browserRules {
		if m := rule.pattern.FindStringSubmatch(ua); m != nil {
			out.Browser, out.BrowserVersion = rule.name, m[1]
			break
		}
	}

	switch {
	case strings.Contains(ua, "iPhone") || strings.Contains(ua, "iPod"):
		out.OS = "iOS"
		if m := iosVersion.FindStringSubmatch(ua); m != nil {
			out.OSVersion = m[1]
		}
	case strings.Contains(ua, "iPad"):
		out.OS = "iPadOS"
		if m := iosVersion.FindStringSubmatch(ua); m != nil {
			out.OSVersion = m[1]
		}
	case strings.Contains(ua, "Android"):
		out.OS = "Android"
		if m := androidVersion.FindStringSubmatch(ua); m != nil {
			out.OSVersion = m[1]
		}
	case strings.Contains(ua, "Windows"):
		out.OS = "Windows"
		if m := windowsVersion.FindStringSubmatch(ua); m != nil {
			// "Windows NT 10.0" is both 10 and 11: the header stopped
			// telling them apart, so neither is claimed.
			out.OSVersion = m[1]
		}
	case strings.Contains(ua, "CrOS"):
		out.OS = "ChromeOS"
	case strings.Contains(ua, "Mac OS X"):
		out.OS = "macOS"
		if m := macVersion.FindStringSubmatch(ua); m != nil {
			out.OSVersion = m[1] + "." + m[2]
		}
	case strings.Contains(ua, "Linux"):
		out.OS = "Linux"
	}

	switch {
	case botPattern.MatchString(ua):
		out.DeviceType = "bot"
	case strings.Contains(ua, "iPad") || strings.Contains(ua, "Tablet") ||
		(strings.Contains(ua, "Android") && !strings.Contains(ua, "Mobile")):
		out.DeviceType = "tablet"
	case strings.Contains(ua, "Mobi") || strings.Contains(ua, "iPhone"):
		out.DeviceType = "mobile"
	default:
		out.DeviceType = "desktop"
	}
	return out
}
