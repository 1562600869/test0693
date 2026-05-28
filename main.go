package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

type LogEntry struct {
	Timestamp time.Time
	Method    string
	Path      string
	Status    int
	Latency   int
}

type pathStats struct {
	totalLatency int
	count        int
}

func main() {
	filePath := flag.String("file", "", "日志文件路径")
	sinceStr := flag.String("since", "", "起始时间过滤，格式: '2006-01-02 15:04'")
	pathPrefix := flag.String("path", "", "路径前缀过滤")
	flag.Parse()

	if *filePath == "" {
		fmt.Fprintln(os.Stderr, "错误: 必须指定 --file 参数")
		flag.Usage()
		os.Exit(1)
	}

	var sinceTime time.Time
	if *sinceStr != "" {
		t, err := time.Parse("2006-01-02 15:04", *sinceStr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "错误: 无法解析 --since 时间: %v\n", err)
			os.Exit(1)
		}
		sinceTime = t
	}

	entries, err := parseLogFile(*filePath, sinceTime, *pathPrefix)
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误: %v\n", err)
		os.Exit(1)
	}

	if len(entries) == 0 {
		fmt.Println("没有匹配的日志记录")
		return
	}

	printSummary(entries)
	printStatusDistribution(entries)
	printTop10SlowEndpoints(entries)
	printHourlyDistribution(entries)
}

func parseLogFile(filePath string, sinceTime time.Time, pathPrefix string) ([]LogEntry, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("无法打开文件: %w", err)
	}
	defer f.Close()

	var entries []LogEntry
	scanner := bufio.NewScanner(f)
	buf := make([]byte, 0, 1024*1024)
	scanner.Buffer(buf, 10*1024*1024)

	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		entry, err := parseLine(line)
		if err != nil {
			fmt.Fprintf(os.Stderr, "警告: 第 %d 行解析失败: %v\n", lineNum, err)
			continue
		}

		if !sinceTime.IsZero() && entry.Timestamp.Before(sinceTime) {
			continue
		}

		if pathPrefix != "" && !strings.HasPrefix(entry.Path, pathPrefix) {
			continue
		}

		entries = append(entries, entry)
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("读取文件失败: %w", err)
	}

	return entries, nil
}

func parseLine(line string) (LogEntry, error) {
	parts := strings.Fields(line)
	if len(parts) < 5 {
		return LogEntry{}, fmt.Errorf("字段不足: %q", line)
	}

	dateStr := parts[0]
	timeStr := parts[1]
	timestamp, err := time.Parse("2006-01-02 15:04:05", dateStr+" "+timeStr)
	if err != nil {
		return LogEntry{}, fmt.Errorf("时间解析失败: %w", err)
	}

	method := parts[2]
	path := parts[3]

	status, err := strconv.Atoi(parts[4])
	if err != nil {
		return LogEntry{}, fmt.Errorf("状态码解析失败: %w", err)
	}

	latency := 0
	if len(parts) >= 6 {
		latency, err = strconv.Atoi(parts[5])
		if err != nil {
			return LogEntry{}, fmt.Errorf("响应时间解析失败: %w", err)
		}
	}

	return LogEntry{
		Timestamp: timestamp,
		Method:    method,
		Path:      path,
		Status:    status,
		Latency:   latency,
	}, nil
}

func printSummary(entries []LogEntry) {
	fmt.Println("========================================")
	fmt.Println("  请求总量")
	fmt.Println("========================================")
	fmt.Printf("  总请求数: %d\n\n", len(entries))
}

func printStatusDistribution(entries []LogEntry) {
	fmt.Println("========================================")
	fmt.Println("  状态码分布")
	fmt.Println("========================================")

	counts := make(map[int]int)
	for _, e := range entries {
		counts[e.Status]++
	}

	statuses := make([]int, 0, len(counts))
	for s := range counts {
		statuses = append(statuses, s)
	}
	sort.Ints(statuses)

	maxCount := 0
	for _, s := range statuses {
		if counts[s] > maxCount {
			maxCount = counts[s]
		}
	}

	barMaxWidth := 40
	total := len(entries)

	for _, s := range statuses {
		cnt := counts[s]
		pct := float64(cnt) / float64(total) * 100
		barLen := 0
		if maxCount > 0 {
			barLen = int(float64(cnt) / float64(maxCount) * float64(barMaxWidth))
		}
		bar := strings.Repeat("█", barLen)
		fmt.Printf("  %d %s %d (%.1f%%)\n", s, bar, cnt, pct)
	}
	fmt.Println()
}

func printTop10SlowEndpoints(entries []LogEntry) {
	fmt.Println("========================================")
	fmt.Println("  Top 10 慢接口 (平均响应时间)")
	fmt.Println("========================================")

	stats := make(map[string]*pathStats)
	for _, e := range entries {
		key := e.Method + " " + e.Path
		if _, ok := stats[key]; !ok {
			stats[key] = &pathStats{}
		}
		stats[key].totalLatency += e.Latency
		stats[key].count++
	}

	type kv struct {
		key    string
		avg    float64
		count  int
		total  int
	}

	var sorted []kv
	for k, v := range stats {
		avg := float64(v.totalLatency) / float64(v.count)
		sorted = append(sorted, kv{key: k, avg: avg, count: v.count, total: v.totalLatency})
	}

	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].avg > sorted[j].avg
	})

	limit := 10
	if len(sorted) < limit {
		limit = len(sorted)
	}

	for i := 0; i < limit; i++ {
		fmt.Printf("  %2d. %s  平均%.1fms  调用%d次\n",
			i+1, sorted[i].key, sorted[i].avg, sorted[i].count)
	}
	fmt.Println()
}

func printHourlyDistribution(entries []LogEntry) {
	fmt.Println("========================================")
	fmt.Println("  每小时请求量分布 (0-23时)")
	fmt.Println("========================================")

	hourly := make(map[int]int)
	for _, e := range entries {
		hourly[e.Timestamp.Hour()]++
	}

	maxCount := 0
	for i := 0; i < 24; i++ {
		if hourly[i] > maxCount {
			maxCount = hourly[i]
		}
	}

	barMaxWidth := 50

	for i := 0; i < 24; i++ {
		cnt := hourly[i]
		barLen := 0
		if maxCount > 0 {
			barLen = int(float64(cnt) / float64(maxCount) * float64(barMaxWidth))
		}
		if cnt == 0 {
			fmt.Printf("  %02d时 | 0\n", i)
		} else {
			bar := strings.Repeat("█", barLen)
			fmt.Printf("  %02d时 | %-50s %d\n", i, bar, cnt)
		}
	}
	fmt.Println()
}
