package bilibili

import (
	"context"
	"fmt"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	htmlTags      = regexp.MustCompile(`<[^>]*>`)
	regionSuffix  = regexp.MustCompile(`[（(](?:仅限|僅限)[^）)]*(?:地区|地區)[）)]`)
	chineseSeason = regexp.MustCompile(`第\s*([一二三四五六七八九十百零〇两兩0-9]+)\s*季`)
	englishSeason = regexp.MustCompile(`(?i)(?:season\s*(\d+)|(\d+)(?:st|nd|rd|th)\s+season)`)
	episodeNumber = regexp.MustCompile(`^(?:第\s*)?(\d+(?:\.\d+)?)(?:\s*[话話集])?$`)
)

func normalizedTitle(title string) string {
	title = html.UnescapeString(htmlTags.ReplaceAllString(title, ""))
	title = regionSuffix.ReplaceAllString(title, "")
	title = chineseSeason.ReplaceAllStringFunc(title, func(value string) string {
		match := chineseSeason.FindStringSubmatch(value)
		number, err := strconv.Atoi(match[1])
		if err != nil {
			number, _ = chineseNumber(match[1])
		}
		if number == 0 {
			return value
		}
		return fmt.Sprintf("season%d", number)
	})
	title = englishSeason.ReplaceAllStringFunc(title, func(value string) string {
		match := englishSeason.FindStringSubmatch(value)
		return "season" + match[1] + match[2]
	})
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, title)
}

func chineseNumber(value string) (int, bool) {
	digits := map[rune]int{'零': 0, '〇': 0, '一': 1, '二': 2, '两': 2, '兩': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
	number, digit := 0, 0
	for _, r := range value {
		if r == '十' || r == '百' {
			unit := 10
			if r == '百' {
				unit = 100
			}
			if digit == 0 {
				digit = 1
			}
			number, digit = number+digit*unit, 0
		} else if n, ok := digits[r]; ok {
			digit = n
		} else {
			return 0, false
		}
	}
	return number + digit, true
}

func (s Season) Episode(sort float64) (Episode, error) {
	if sort <= 0 || math.IsNaN(sort) || math.IsInf(sort, 0) {
		return Episode{}, fmt.Errorf("无效的集数")
	}
	var found Episode
	for _, episode := range s.Episodes {
		match := episodeNumber.FindStringSubmatch(strings.TrimSpace(episode.Title))
		if match == nil {
			continue // Never substitute a trailer or infer numbering from its index.
		}
		number, _ := strconv.ParseFloat(match[1], 64)
		if number != sort || episode.CID <= 0 {
			continue
		}
		if found.CID > 0 && found.CID != episode.CID {
			return Episode{}, fmt.Errorf("B 站第 %g 集存在多个版本，已跳过弹幕", sort)
		}
		found = episode
	}
	if found.CID == 0 {
		return Episode{}, fmt.Errorf("B 站番剧 %s 未找到第 %g 集正片", s.Title, sort)
	}
	return found, nil
}

// Match exact series titles (including season) and explicit episode labels.
// An upload's page index alone does not establish an anime episode number.
var videoEpisodeSuffix = regexp.MustCompile(`(?i)(?:第\s*(\d+(?:\.\d+)?)\s*[集话話]|(?:EP(?:ISODE)?|E)\s*(\d+(?:\.\d+)?))[\s】\])]*$`)

func videoTitleMatch(title, name string, episode float64) (series, single bool) {
	wanted := normalizedTitle(name)
	if wanted == "" {
		return false, false
	}
	if normalizedTitle(title) == wanted {
		return true, false
	}
	index := videoEpisodeSuffix.FindStringSubmatchIndex(title)
	if index == nil {
		return false, false
	}
	start, end := index[2], index[3]
	if start < 0 {
		start, end = index[4], index[5]
	}
	n, err := strconv.ParseFloat(title[start:end], 64)
	return false, err == nil && n == episode && normalizedTitle(title[:index[0]]) == wanted
}

func (c *Client) MatchVideoEpisode(ctx context.Context, names []string, episode float64) (int64, error) {
	seen := make(map[string]bool)
	var matched int64
	for _, name := range names {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		items, err := c.Search(ctx, name, "video", 1)
		if err != nil {
			return 0, err
		}
		for _, item := range items {
			series, single := videoTitleMatch(item.Title, name, episode)
			if !series && !single {
				continue
			}
			details, err := c.Details(ctx, "video", item.ID)
			if err != nil {
				return 0, err
			}
			series, single = videoTitleMatch(details.Title, name, episode)
			for _, part := range details.Parts {
				if !(single && len(details.Parts) == 1 || series && part.episode == episode) {
					continue
				}
				if matched > 0 && matched != part.CID {
					return 0, fmt.Errorf("有多个符合条件的普通视频或分 P，请手选弹幕来源")
				}
				matched = part.CID
			}
		}
	}
	if matched == 0 {
		return 0, fmt.Errorf("未找到名称和集数相符的普通视频，请手选弹幕来源")
	}
	return matched, nil
}
