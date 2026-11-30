package service

import (
	"strings"
	"testing"
)

func TestParseTime(t *testing.T) {
	if hour, minute, err := ParseTime("13:05"); err != nil || hour != 13 || minute != 5 {
		t.Fatalf("got %d:%d %v", hour, minute, err)
	}
	for _, bad := range []string{"", "13", "24:00", "12:60", "noon", "1:2:3"} {
		if _, _, err := ParseTime(bad); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}

func TestPlists(t *testing.T) {
	sync := SyncPlist("/opt/bin/shipline", "/tmp/a&b.log")
	for _, want := range []string{"<string>com.shipline.sync</string>", "<string>/opt/bin/shipline</string>", "<string>sync</string>", "<integer>1800</integer>", "/tmp/a&amp;b.log"} {
		if !strings.Contains(sync, want) {
			t.Errorf("sync plist lacks %q", want)
		}
	}
	remind := RemindPlist("/opt/bin/shipline", "/tmp/x.log", 13, 0)
	for _, want := range []string{"com.shipline.remind", "<string>remind</string>", "<key>Hour</key>\n    <integer>13</integer>", "<key>Minute</key>\n    <integer>0</integer>"} {
		if !strings.Contains(remind, want) {
			t.Errorf("remind plist lacks %q", want)
		}
	}
}

func TestExtractPlist(t *testing.T) {
	body := ExtractPlist("/opt/bin/shipline", "/tmp/x.log")
	for _, want := range []string{"com.shipline.extract", "<string>extract</string>", "<key>Weekday</key>\n      <integer>1</integer>", "<key>Weekday</key>\n      <integer>4</integer>", "<key>Hour</key>\n      <integer>10</integer>"} {
		if !strings.Contains(body, want) {
			t.Errorf("extract plist lacks %q", want)
		}
	}
}

func TestSystemdUnits(t *testing.T) {
	units := SystemdUnits("/usr/bin/shipline", 9, 30, true, false)
	if len(units) != 4 {
		t.Fatalf("got %d units", len(units))
	}
	if !strings.Contains(units[3].Body, "OnCalendar=*-*-* 09:30:00") || !strings.Contains(units[0].Body, "ExecStart=/usr/bin/shipline sync --quiet") {
		t.Fatalf("unit bodies wrong: %+v", units)
	}
	if got := len(SystemdUnits("/usr/bin/shipline", 0, 0, false, false)); got != 2 {
		t.Fatalf("without a reminder there are %d units", got)
	}
	extract := SystemdUnits("/usr/bin/shipline", 0, 0, false, true)
	if len(extract) != 4 || !strings.Contains(extract[3].Body, "OnCalendar=Mon,Thu *-*-* 10:30:00") || !strings.Contains(extract[2].Body, "ExecStart=/usr/bin/shipline extract") {
		t.Fatalf("extract units wrong: %+v", extract)
	}
}
