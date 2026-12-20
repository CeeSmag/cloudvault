package media

import (
	"fmt"
	"math"
	"net/url"
	"strings"
)

// NormalizeHLSQuality returns "720p", "480p", or "original".
func NormalizeHLSQuality(q string) string {
	switch strings.ToLower(strings.TrimSpace(q)) {
	case "720p":
		return "720p"
	case "480p":
		return "480p"
	default:
		return "original"
	}
}

// RenderHLSPlaylist formats the VOD M3U8 playlist referencing /api/fs/video/hls/segment.
func RenderHLSPlaylist(relPath, quality string, duration float64) string {
	segDurations := computeHLSSegmentDurations(duration)

	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	b.WriteString("#EXT-X-VERSION:3\n")
	fmt.Fprintf(&b, "#EXT-X-TARGETDURATION:%d\n", hlsTargetDuration)
	b.WriteString("#EXT-X-MEDIA-SEQUENCE:0\n")
	b.WriteString("#EXT-X-PLAYLIST-TYPE:VOD\n")

	escPath := url.QueryEscape(relPath)
	escQuality := url.QueryEscape(quality)
	for i, dur := range segDurations {
		fmt.Fprintf(&b, "#EXTINF:%.6f,\n", dur)
		fmt.Fprintf(&b, "/api/fs/video/hls/segment?path=%s&quality=%s&seg=%d\n", escPath, escQuality, i)
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	return b.String()
}

func computeHLSSegmentDurations(totalDuration float64) []float64 {
	if totalDuration <= 0 {
		return []float64{hlsSegmentSeconds}
	}
	fullCount := int(math.Floor(totalDuration / hlsSegmentSeconds))
	rem := totalDuration - float64(fullCount)*hlsSegmentSeconds

	if fullCount == 0 {
		return []float64{math.Max(0.5, totalDuration)}
	}

	segments := make([]float64, fullCount)
	for i := range fullCount {
		segments[i] = hlsSegmentSeconds
	}
	if rem >= 0.3 {
		segments = append(segments, rem)
	} else if rem > 0 {
		segments[len(segments)-1] += rem
	}
	return segments
}
