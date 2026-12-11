package schedule

import (
	"testing"
	"time"
)

var hcm = time.FixedZone("ICT", 7*3600)

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, hcm)
	if err != nil {
		panic(err)
	}
	return t
}

func TestNext(t *testing.T) {
	cases := []struct {
		name string
		spec Spec
		from string
		want []string
	}{
		{"every 15 min", Spec{Type: Minutes, Every: 15}, "2026-01-01 10:07",
			[]string{"2026-01-01 10:15", "2026-01-01 10:30", "2026-01-01 10:45", "2026-01-01 11:00"}},
		{"on the minute is strictly after", Spec{Type: Minutes, Every: 5}, "2026-01-01 10:05",
			[]string{"2026-01-01 10:10"}},
		{"every 6 hours at :30", Spec{Type: Hourly, Every: 6, Minute: 30}, "2026-01-01 07:00",
			[]string{"2026-01-01 12:30", "2026-01-01 18:30", "2026-01-02 00:30"}},
		{"daily 03:00", Spec{Type: Daily, Hour: 3}, "2026-12-31 03:00",
			[]string{"2027-01-01 03:00", "2027-01-02 03:00"}},
		{"weekly mon+fri", Spec{Type: Weekly, Hour: 2, Minute: 15, Weekdays: []int{1, 5}}, "2026-12-11 12:00", // a Friday
			[]string{"2026-12-14 02:15", "2026-12-18 02:15", "2026-12-21 02:15"}},
		{"monthly last day", Spec{Type: Monthly, Day: 0, Hour: 23, Minute: 59}, "2027-01-31 23:59",
			[]string{"2027-02-28 23:59", "2027-03-31 23:59", "2027-04-30 23:59"}},
		{"leap february", Spec{Type: Monthly, Day: 0, Hour: 0}, "2028-02-01 00:00",
			[]string{"2028-02-29 00:00"}},
		{"monthly 15th", Spec{Type: Monthly, Day: 15, Hour: 4}, "2026-12-15 04:01",
			[]string{"2027-01-15 04:00"}},
		{"cron step and range", Spec{Type: Cron, Expr: "*/20 8-9 * * *"}, "2026-01-01 09:41",
			[]string{"2026-01-02 08:00", "2026-01-02 08:20", "2026-01-02 08:40", "2026-01-02 09:00"}},
		{"cron 31st skips short months", Spec{Type: Cron, Expr: "0 0 31 * *"}, "2027-01-31 00:00",
			[]string{"2027-03-31 00:00", "2027-05-31 00:00"}},
		{"cron dom or dow", Spec{Type: Cron, Expr: "0 12 1 * 0"}, "2026-11-28 00:00", // Sat
			[]string{"2026-11-29 12:00", "2026-12-01 12:00", "2026-12-06 12:00"}},
		{"cron sunday as 7", Spec{Type: Cron, Expr: "0 0 * * 7"}, "2026-12-11 00:00",
			[]string{"2026-12-13 00:00"}},
		{"macro", Spec{Type: Cron, Expr: "@daily"}, "2026-12-11 00:00",
			[]string{"2026-12-12 00:00"}},
		{"list with start/step", Spec{Type: Cron, Expr: "5/30,1 * * * *"}, "2026-01-01 10:02",
			[]string{"2026-01-01 10:05", "2026-01-01 10:35", "2026-01-01 11:01"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, err := Compile(c.spec)
			if err != nil {
				t.Fatal(err)
			}
			got := s.Upcoming(at(c.from), len(c.want))
			for i, w := range c.want {
				if i >= len(got) || !got[i].Equal(at(w)) {
					t.Fatalf("run %d: got %v, want %s", i, got, w)
				}
			}
		})
	}
}

func TestInvalid(t *testing.T) {
	bad := []Spec{
		{Type: Minutes, Every: 7},
		{Type: Hourly, Every: 5},
		{Type: Daily, Hour: 24},
		{Type: Daily, Minute: -1},
		{Type: Weekly},
		{Type: Weekly, Weekdays: []int{7}},
		{Type: Monthly, Day: 29},
		{Type: "yearly"},
		{Type: Cron, Expr: "* * * *"},
		{Type: Cron, Expr: "60 * * * *"},
		{Type: Cron, Expr: "* * * 13 *"},
		{Type: Cron, Expr: "5-1 * * * *"},
		{Type: Cron, Expr: "*/0 * * * *"},
		{Type: Cron, Expr: "0 0 30 2 *"},
		{Type: Cron, Expr: "a * * * *"},
	}
	for _, s := range bad {
		if _, err := Compile(s); err == nil {
			t.Errorf("%+v: accepted", s)
		}
	}
}

func TestDescribe(t *testing.T) {
	cases := map[string]Spec{
		"Mỗi 5 phút":                    {Type: Minutes, Every: 5},
		"Mỗi giờ, vào phút 7":           {Type: Hourly, Every: 1, Minute: 7},
		"Lúc 03:00 mỗi ngày":            {Type: Daily, Hour: 3},
		"Lúc 02:15 Thứ 2, Chủ nhật":     {Type: Weekly, Hour: 2, Minute: 15, Weekdays: []int{0, 1}},
		"Lúc 23:59 ngày cuối mỗi tháng": {Type: Monthly, Hour: 23, Minute: 59},
		"Cron: 0 3 * * *":               {Type: Cron, Expr: " 0  3 * * * "},
	}
	for want, s := range cases {
		if got := Describe(s); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestPeriod(t *testing.T) {
	s, _ := Compile(Spec{Type: Daily, Hour: 3})
	if p := s.Period(at("2026-01-01 00:00")); p != 24*time.Hour {
		t.Fatal(p)
	}
}
