// oref_alerts fetches alert history from the Israeli Home Front Command (Pikud HaOref)
// for a given city, then organises the events in a table for pattern analysis.
//
// Usage:
//
//	go run ./oref_alerts [flags] [city]
//
// Flags:
//
//	-demo         Run with built-in sample data (no network required)
//	-file <path>  Load alerts from a local JSON file instead of the API
//
// Examples:
//
//	go run ./oref_alerts שוהם
//	go run ./oref_alerts -demo
//	go run ./oref_alerts -file alerts.json שוהם
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

// Alert represents a single alert record returned by the Pikud HaOref history API.
type Alert struct {
	// AlertDate formatted as "2006-01-02 15:04:05" or "02/01/2006 15:04:05"
	AlertDate string `json:"alertDate"`
	Title     string `json:"title"`
	Data      string `json:"data"`
	Category  int    `json:"category"`
}

const (
	titleRocket  = "ירי רקטות וטילים"
	titleWarning = "בדקות הקרובות צפויות להתקבל התרעות באזורך"
)

// Pikud HaOref public API – returns the last ~24h of alerts.
// For multi-day history the site uses pagination; see fetchAllAlerts.
const apiURL = "https://www.oref.org.il/warningMessages/alert/History/AlertsHistory.json"

// ────────────────────────────────────────────────────────────────────────────
// HTTP helpers
// ────────────────────────────────────────────────────────────────────────────

func buildRequest(url string) (*http.Request, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Referer", "https://www.oref.org.il/")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "he-IL,he;q=0.9,en-US;q=0.8")
	req.Header.Set("User-Agent",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "+
			"(KHTML, like Gecko) Chrome/122.0.0.0 Safari/537.36")
	return req, nil
}

func fetchJSON(url string) ([]byte, error) {
	req, err := buildRequest(url)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %s", resp.Status)
	}
	return io.ReadAll(resp.Body)
}

func decodeAlerts(body []byte) ([]Alert, error) {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	var alerts []Alert
	if err := json.Unmarshal(body, &alerts); err != nil {
		return nil, fmt.Errorf("JSON decode: %w\nsnippet: %.200s", err, trimmed)
	}
	return alerts, nil
}

// fetchAllAlerts fetches the full history for the past `days` days by
// iterating over the API's date-range query parameters.
// The Pikud HaOref API supports:
//
//	GET /warningMessages/alert/History/AlertsHistory.json?fromDate=DD.MM.YYYY&toDate=DD.MM.YYYY
func fetchAllAlerts(days int) ([]Alert, error) {
	const dateFmt = "02.01.2006"
	now := time.Now()

	var all []Alert
	// Fetch week by week to stay within API limits.
	for offset := 0; offset < days; offset += 7 {
		toDate := now.AddDate(0, 0, -offset)
		fromDate := toDate.AddDate(0, 0, -7)
		if diff := days - offset; diff < 7 {
			fromDate = now.AddDate(0, 0, -days)
		}

		url := fmt.Sprintf("%s?fromDate=%s&toDate=%s",
			apiURL,
			fromDate.Format(dateFmt),
			toDate.Format(dateFmt),
		)

		body, err := fetchJSON(url)
		if err != nil {
			// Try without date params on first attempt (some deployments ignore them).
			if offset == 0 {
				body, err = fetchJSON(apiURL)
			}
			if err != nil {
				return nil, err
			}
		}
		chunk, err := decodeAlerts(body)
		if err != nil {
			return nil, err
		}
		all = append(all, chunk...)
	}
	return dedup(all), nil
}

// dedup removes duplicate alerts (same date + title + data).
func dedup(alerts []Alert) []Alert {
	seen := make(map[string]bool)
	out := alerts[:0]
	for _, a := range alerts {
		key := a.AlertDate + "|" + a.Title + "|" + a.Data
		if !seen[key] {
			seen[key] = true
			out = append(out, a)
		}
	}
	return out
}

// ────────────────────────────────────────────────────────────────────────────
// Date parsing
// ────────────────────────────────────────────────────────────────────────────

func parseDate(s string) (time.Time, error) {
	loc, _ := time.LoadLocation("Asia/Jerusalem")
	formats := []string{
		"2006-01-02 15:04:05",
		"02/01/2006 15:04:05",
		"2006-01-02T15:04:05",
		"2006-01-02T15:04:05Z07:00",
	}
	for _, f := range formats {
		if t, err := time.ParseInLocation(f, s, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unknown format: %q", s)
}

// ────────────────────────────────────────────────────────────────────────────
// Display helpers
// ────────────────────────────────────────────────────────────────────────────

func hebrewDay(d time.Weekday) string {
	return map[time.Weekday]string{
		time.Sunday:    "ראשון",
		time.Monday:    "שני",
		time.Tuesday:   "שלישי",
		time.Wednesday: "רביעי",
		time.Thursday:  "חמישי",
		time.Friday:    "שישי",
		time.Saturday:  "שבת",
	}[d]
}

func printSeparator(char string, width int) {
	fmt.Println(strings.Repeat(char, width))
}

func printTable(title string, events []time.Time) {
	fmt.Println()
	printSeparator("═", 58)
	fmt.Printf("  %s\n", title)
	printSeparator("═", 58)
	if len(events) == 0 {
		fmt.Println("  (אין אירועים בחודש האחרון)")
		return
	}
	fmt.Printf("  %-4s  %-12s  %-8s  %s\n", "#", "תאריך", "שעה", "יום בשבוע")
	fmt.Printf("  %-4s  %-12s  %-8s  %s\n", "----", "----------", "--------", "---------")
	for i, t := range events {
		fmt.Printf("  %-4d  %-12s  %-8s  %s\n",
			i+1,
			t.Format("02/01/2006"),
			t.Format("15:04:05"),
			hebrewDay(t.Weekday()),
		)
	}
	fmt.Printf("\n  סה\"כ: %d אירועים\n", len(events))
}

func barChart(label string, counts []int, categories []string) {
	if len(counts) == 0 {
		return
	}
	maxCount := 0
	for _, c := range counts {
		if c > maxCount {
			maxCount = c
		}
	}
	if maxCount == 0 {
		return
	}

	const barWidth = 28
	fmt.Printf("\n  %s\n", label)
	printSeparator("─", 50)
	for i, c := range counts {
		barLen := int(math.Round(float64(c) / float64(maxCount) * barWidth))
		bar := strings.Repeat("█", barLen)
		marker := ""
		if c == maxCount {
			marker = " ◄ שיא"
		}
		fmt.Printf("  %-8s  %-28s  %d%s\n", categories[i], bar, c, marker)
	}
}

func hourHistogram(label string, events []time.Time) {
	counts := make([]int, 24)
	for _, t := range events {
		counts[t.Hour()]++
	}
	cats := make([]string, 24)
	for h := range cats {
		cats[h] = fmt.Sprintf("%02d:00", h)
	}
	barChart(label+" (לפי שעה)", counts, cats)
}

func dayHistogram(label string, events []time.Time) {
	counts := make([]int, 7)
	for _, t := range events {
		counts[int(t.Weekday())]++
	}
	days := []time.Weekday{
		time.Sunday, time.Monday, time.Tuesday, time.Wednesday,
		time.Thursday, time.Friday, time.Saturday,
	}
	cats := make([]string, 7)
	for i, d := range days {
		cats[i] = hebrewDay(d)
	}
	// Reorder counts to match days slice.
	ordered := make([]int, 7)
	for i, d := range days {
		ordered[i] = counts[int(d)]
	}
	barChart(label+" (לפי יום)", ordered, cats)
}

func peakSummary(label string, events []time.Time) {
	if len(events) == 0 {
		return
	}
	counts := make([]int, 24)
	for _, t := range events {
		counts[t.Hour()]++
	}
	maxCount := 0
	for _, c := range counts {
		if c > maxCount {
			maxCount = c
		}
	}
	var peaks []string
	for h, c := range counts {
		if c == maxCount {
			peaks = append(peaks, fmt.Sprintf("%02d:00", h))
		}
	}
	fmt.Printf("  [%s] שעת שיא: %s (%d אירועים)\n",
		label, strings.Join(peaks, ", "), maxCount)
}

// ────────────────────────────────────────────────────────────────────────────
// Demo data
// ────────────────────────────────────────────────────────────────────────────

func demoAlerts() []Alert {
	now := time.Now()
	make := func(daysAgo int, hour int, min int, title string) Alert {
		t := now.AddDate(0, 0, -daysAgo).
			Truncate(24 * time.Hour).
			Add(time.Duration(hour)*time.Hour + time.Duration(min)*time.Minute)
		return Alert{
			AlertDate: t.Format("2006-01-02 15:04:05"),
			Title:     title,
			Data:      "שוהם",
		}
	}
	return []Alert{
		make(2, 6, 12, titleWarning),
		make(2, 6, 15, titleRocket),
		make(5, 14, 33, titleRocket),
		make(5, 14, 35, titleRocket),
		make(8, 6, 55, titleWarning),
		make(8, 7, 2, titleRocket),
		make(10, 19, 20, titleWarning),
		make(10, 19, 25, titleRocket),
		make(13, 6, 10, titleWarning),
		make(13, 6, 18, titleRocket),
		make(16, 22, 45, titleRocket),
		make(18, 14, 5, titleWarning),
		make(18, 14, 10, titleRocket),
		make(21, 6, 30, titleWarning),
		make(21, 6, 37, titleRocket),
		make(24, 9, 15, titleRocket),
		make(27, 6, 0, titleWarning),
		make(27, 6, 8, titleRocket),
		make(29, 14, 50, titleWarning),
		make(29, 14, 55, titleRocket),
	}
}

// ────────────────────────────────────────────────────────────────────────────
// main
// ────────────────────────────────────────────────────────────────────────────

func main() {
	demo := flag.Bool("demo", false, "הרץ עם נתוני דוגמה (ללא רשת)")
	filePath := flag.String("file", "", "נתיב לקובץ JSON מקומי")
	flag.Parse()

	city := "שוהם"
	if flag.NArg() > 0 {
		city = strings.Join(flag.Args(), " ")
	}

	fmt.Printf("מושך היסטוריית התרעות עבור: %s\n", city)
	fmt.Println("מקור: פיקוד העורף — https://www.oref.org.il/")

	var alerts []Alert

	switch {
	case *demo:
		fmt.Println("(מצב הדגמה — נתוני דוגמה בלבד)")
		alerts = demoAlerts()

	case *filePath != "":
		body, err := os.ReadFile(*filePath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "שגיאה בקריאת קובץ: %v\n", err)
			os.Exit(1)
		}
		alerts, err = decodeAlerts(body)
		if err != nil {
			fmt.Fprintf(os.Stderr, "שגיאה בפירוש JSON: %v\n", err)
			os.Exit(1)
		}

	default:
		var err error
		fmt.Println("מתחבר ל-API...")
		alerts, err = fetchAllAlerts(30)
		if err != nil {
			fmt.Fprintf(os.Stderr, "שגיאה: %v\n\nרמז: הרץ עם -demo לבדיקה ללא רשת.\n", err)
			os.Exit(1)
		}
	}

	// ── Filter: city + last 30 days ──────────────────────────────────────────
	cutoff := time.Now().AddDate(0, -1, 0)
	var rocketTimes []time.Time
	var warningTimes []time.Time

	for _, a := range alerts {
		if !strings.Contains(a.Data, city) {
			continue
		}
		t, err := parseDate(a.AlertDate)
		if err != nil {
			fmt.Fprintf(os.Stderr, "אזהרה: לא ניתן לפרש תאריך %q: %v\n", a.AlertDate, err)
			continue
		}
		if t.Before(cutoff) {
			continue
		}
		switch a.Title {
		case titleRocket:
			rocketTimes = append(rocketTimes, t)
		case titleWarning:
			warningTimes = append(warningTimes, t)
		}
	}

	sort.Slice(rocketTimes, func(i, j int) bool { return rocketTimes[i].Before(rocketTimes[j]) })
	sort.Slice(warningTimes, func(i, j int) bool { return warningTimes[i].Before(warningTimes[j]) })

	// ── Tables ───────────────────────────────────────────────────────────────
	printTable("ירי רקטות וטילים  (אזעקה בפועל)", rocketTimes)
	printTable("בדקות הקרובות צפויות להתקבל התרעות באזורך  (אזהרה מוקדמת)", warningTimes)

	// ── Pattern analysis ─────────────────────────────────────────────────────
	fmt.Println()
	printSeparator("═", 58)
	fmt.Println("  ניתוח דפוסים לצורך תחזיות עתידיות")
	printSeparator("═", 58)

	hourHistogram("ירי רקטות וטילים", rocketTimes)
	dayHistogram("ירי רקטות וטילים", rocketTimes)

	hourHistogram("אזהרה מוקדמת", warningTimes)
	dayHistogram("אזהרה מוקדמת", warningTimes)

	fmt.Println()
	printSeparator("─", 58)
	fmt.Println("  סיכום שעות שיא:")
	peakSummary("ירי רקטות וטילים", rocketTimes)
	peakSummary("אזהרה מוקדמת", warningTimes)
}
