package cleaner

import "time"

// parseCreatedAt 按指定时区解析时间，无法解析时返回 false。
func parseCreatedAt(value string, location *time.Location) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed, true
		}
	}
	for _, layout := range []string{time.DateTime, time.DateOnly} {
		if parsed, err := time.ParseInLocation(layout, value, location); err == nil {
			return parsed, true
		}
	}
	return time.Time{}, false
}

// displayTime 将时间转换为指定时区并格式化为日期。
func displayTime(value string, location *time.Location) string {
	if parsed, ok := parseCreatedAt(value, location); ok {
		return parsed.In(location).Format(time.DateOnly)
	}
	if len(value) > 10 {
		return value[:10]
	}
	return value
}
