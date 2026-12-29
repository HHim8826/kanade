package locale

import "testing"

func TestMatch(t *testing.T) {
	for accept, want := range map[string]string{
		"":                                   "",
		"*":                                  "",
		"fr-FR":                              "",
		"fr-FR, ja-JP":                       "ja",
		"zh-HK":                              Base,
		"zh":                                 Base,
		"zh-SG":                              "zh-Hans",
		"zh-Hant-CN":                         Base,
		"zh-Hans-TW,en;q=0.9":                "zh-Hans",
		"zh-CN,zh;q=0.9,en;q=0.8":            "zh-Hans",
		"en-GB,en;q=0.9":                     "en",
		"ja;q=0.5, en;q=0.8":                 "en",
		"en;q=0, ja;q=0.1":                   "ja",
		"de-DE,de;q=0.9,en-US;q=0.8,en;q=.7": "en",
		"en;q=zz, ja":                        "ja",
	} {
		if got := Match(accept); got != want {
			t.Errorf("%q: %q, want %q", accept, got, want)
		}
	}
}
