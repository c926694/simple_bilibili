package ffmpeg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"

	"simple_bilibili/backend/internal/config"
)

var (
	DefaultMaxConcurrent, DefaultThreads = resolveTranscodeResources(runtime.GOMAXPROCS(0))
)

const (
	// 原画 1080P 源视频码率低于该阈值时走流拷贝秒切，超出后按码率上限重新编码。
	maxDirectCopyBitRate = 3800_000
	coverThumbMaxWidth   = 480
)

func resolveTranscodeResources(cpus int) (int, int) {
	budget := max(2, cpus-2)
	maxConcurrent := min(8, max(1, budget/4))
	threads := min(8, max(2, budget/maxConcurrent))
	return maxConcurrent, threads
}

var ErrInvalidMedia = errors.New("视频文件损坏或没有可用的视频流")

type Meta struct {
	DurationSec int
	Width       int
	Height      int
	BitRate     int64
	HasAudio    bool
	VideoCodec  string
	PixFmt      string
	AudioCodec  string
}

type Quality struct {
	Name         string
	Height       int
	CRF          string
	MaxRate      string
	BufSize      string
	AudioBitRate string
	TargetRate   int64
}

type MasterVariant struct {
	Name      string
	Width     int
	Height    int
	Bandwidth int64
	URI       string
}

type Client struct {
	binary      string
	probeBinary string
	webpOnce    sync.Once
	webpEnabled bool
}

func New(cfg config.FFmpeg) *Client {
	return &Client{binary: cfg.Binary, probeBinary: cfg.ProbeBinary}
}

func (c *Client) supportsWebP(ctx context.Context) bool {
	c.webpOnce.Do(func() {
		out, err := exec.CommandContext(ctx, c.binary, "-hide_banner", "-encoders").Output()
		if err == nil && strings.Contains(string(out), "libwebp") {
			c.webpEnabled = true
		}
	})
	return c.webpEnabled
}

func (c *Client) Probe(ctx context.Context, inputPath string) (Meta, error) {
	output, err := run(ctx, c.probeBinary, "-v", "error", "-show_entries", "format=duration,bit_rate:stream=codec_type,codec_name,pix_fmt,width,height,duration,bit_rate:stream_disposition=attached_pic", "-of", "json", inputPath)
	if err != nil {
		return Meta{}, err
	}
	var probe struct {
		Format struct {
			Duration string
			BitRate  string `json:"bit_rate"`
		}
		Streams []struct {
			CodecType   string `json:"codec_type"`
			CodecName   string `json:"codec_name"`
			PixFmt      string `json:"pix_fmt"`
			Width       int
			Height      int
			Duration    string
			BitRate     string `json:"bit_rate"`
			Disposition struct {
				AttachedPic int `json:"attached_pic"`
			}
		}
	}
	if err := json.Unmarshal(output, &probe); err != nil {
		return Meta{}, fmt.Errorf("解析 ffprobe 结果: %w", err)
	}
	meta := Meta{}
	duration := probe.Format.Duration
	if rate, err := strconv.ParseInt(probe.Format.BitRate, 10, 64); err == nil && rate > 0 {
		meta.BitRate = rate
	}
	for _, stream := range probe.Streams {
		if stream.CodecType == "audio" && !meta.HasAudio {
			meta.HasAudio = true
			meta.AudioCodec = strings.ToLower(stream.CodecName)
		}
		if stream.CodecType == "video" && stream.Disposition.AttachedPic == 0 && meta.Height == 0 {
			meta.Width, meta.Height = stream.Width, stream.Height
			meta.VideoCodec = strings.ToLower(stream.CodecName)
			meta.PixFmt = strings.ToLower(stream.PixFmt)
			if duration == "" || duration == "N/A" {
				duration = stream.Duration
			}
			if meta.BitRate == 0 {
				if rate, err := strconv.ParseInt(stream.BitRate, 10, 64); err == nil && rate > 0 {
					meta.BitRate = rate
				}
			}
		}
	}
	if meta.Width < 2 || meta.Height < 2 {
		return Meta{}, ErrInvalidMedia
	}
	seconds, err := strconv.ParseFloat(duration, 64)
	if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 || seconds > math.MaxInt32 {
		return Meta{}, ErrInvalidMedia
	}
	meta.DurationSec = max(1, int(seconds))
	return meta, nil
}

func (c *Client) ExtractCover(ctx context.Context, inputPath, outputPath string, durationSec int) error {
	at := "0"
	if durationSec > 1 {
		at = "1"
	}
	_, err := run(ctx, c.binary, "-nostdin", "-v", "error", "-xerror", "-y", "-ss", at, "-i", inputPath, "-map", "0:V:0", "-frames:v", "1", "-update", "1", "-q:v", "3", outputPath)
	return err
}

// GenerateThumbnail 生成适配列表卡片展示的宽 480px 缩略图，优先编码为 WebP。
func (c *Client) GenerateThumbnail(ctx context.Context, inputPath, outDir string) (path, ext, contentType string, err error) {
	filter := fmt.Sprintf("scale='min(%d,iw)':-2", coverThumbMaxWidth)
	if c.supportsWebP(ctx) {
		out := filepath.Join(outDir, "thumb.webp")
		_, err = run(ctx, c.binary, "-nostdin", "-v", "error", "-xerror", "-y", "-i", inputPath,
			"-frames:v", "1", "-vf", filter, "-c:v", "libwebp", "-quality", "75", "-compression_level", "4", out)
		return out, "webp", "image/webp", err
	}
	out := filepath.Join(outDir, "thumb.jpg")
	_, err = run(ctx, c.binary, "-nostdin", "-v", "error", "-xerror", "-y", "-i", inputPath,
		"-frames:v", "1", "-vf", filter, "-q:v", "6", "-update", "1", out)
	return out, "jpg", "image/jpeg", err
}

func PlannedQualities(meta Meta) []Quality {
	specs := []Quality{
		{Name: "1080p", Height: 1080, CRF: "23", MaxRate: "3500k", BufSize: "7000k", AudioBitRate: "128k", TargetRate: 3_628_000},
		{Name: "720p", Height: 720, CRF: "24", MaxRate: "1800k", BufSize: "3600k", AudioBitRate: "128k", TargetRate: 1_928_000},
		{Name: "480p", Height: 480, CRF: "25", MaxRate: "750k", BufSize: "1500k", AudioBitRate: "96k", TargetRate: 846_000},
		{Name: "360p", Height: 360, CRF: "27", MaxRate: "400k", BufSize: "800k", AudioBitRate: "64k", TargetRate: 464_000},
	}
	qualities := make([]Quality, 0, len(specs))
	for _, spec := range specs {
		if spec.Name != "360p" && meta.Height < spec.Height {
			continue
		}
		target := min(meta.Height, spec.Height)
		target -= target % 2
		if target < 2 {
			target = 2
		}
		spec.Height = target
		qualities = append(qualities, spec)
	}
	return qualities
}

func ScaledDimensions(meta Meta, targetHeight int) (int, int) {
	if meta.Width <= 0 || meta.Height <= 0 {
		return targetHeight * 16 / 9, targetHeight
	}
	width := int(math.Round(float64(meta.Width) * float64(targetHeight) / float64(meta.Height)))
	width -= width % 2
	if width < 2 {
		width = 2
	}
	return width, targetHeight
}

func BuildMasterPlaylist(variants []MasterVariant) string {
	ordered := append([]MasterVariant(nil), variants...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Bandwidth != ordered[j].Bandwidth {
			return ordered[i].Bandwidth < ordered[j].Bandwidth
		}
		return ordered[i].Height < ordered[j].Height
	})
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n")
	for _, v := range ordered {
		bandwidth := max(int64(250_000), v.Bandwidth)
		fmt.Fprintf(&b, "#EXT-X-STREAM-INF:BANDWIDTH=%d,RESOLUTION=%dx%d\n%s\n",
			bandwidth, v.Width, v.Height, v.URI)
	}
	return b.String()
}

func canCopyVideo(meta Meta, quality Quality) bool {
	if quality.Height != meta.Height || meta.VideoCodec != "h264" || meta.PixFmt != "yuv420p" {
		return false
	}
	limit := quality.TargetRate
	if quality.Name == "1080p" {
		limit = maxDirectCopyBitRate
	}
	return meta.BitRate > 0 && meta.BitRate <= limit
}

func (c *Client) TranscodeQuality(ctx context.Context, inputPath, outDir string, meta Meta, quality Quality, threads int) error {
	dir := filepath.Join(outDir, quality.Name)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("创建 HLS 目录: %w", err)
	}
	n := strconv.Itoa(threads)
	copyVideo := canCopyVideo(meta, quality)
	args := []string{"-nostdin", "-v", "error", "-xerror", "-y"}
	if !copyVideo {
		args = append(args, "-threads", n)
	}
	args = append(args, "-i", inputPath, "-map", "0:V:0")
	if copyVideo {
		args = append(args, "-c:v", "copy")
	} else {
		args = append(args, "-vf", fmt.Sprintf("scale=-2:%d", quality.Height), "-filter_threads", n,
			"-c:v", "libx264", "-pix_fmt", "yuv420p", "-threads", n, "-preset", "veryfast",
			"-crf", quality.CRF, "-maxrate", quality.MaxRate, "-bufsize", quality.BufSize,
			"-force_key_frames", "expr:gte(t,n_forced*4)")
	}
	args = appendAudioArgs(args, meta, quality.AudioBitRate)
	args = append(args, "-f", "hls", "-hls_time", "4", "-hls_playlist_type", "vod", "-hls_flags", "independent_segments",
		"-hls_segment_filename", filepath.Join(dir, "seg_%05d.ts"), filepath.Join(dir, "index.m3u8"))
	_, err := run(ctx, c.binary, args...)
	return err
}

func (c *Client) TranscodeLowerQualities(ctx context.Context, inputPath, outDir string, meta Meta, qualities []Quality, threads int) error {
	if len(qualities) == 0 {
		return nil
	}
	if len(qualities) == 1 {
		return c.TranscodeQuality(ctx, inputPath, outDir, meta, qualities[0], threads)
	}
	for _, quality := range qualities {
		if err := os.MkdirAll(filepath.Join(outDir, quality.Name), 0o750); err != nil {
			return fmt.Errorf("创建 HLS 目录: %w", err)
		}
	}
	n := strconv.Itoa(threads)
	filter := buildSplitFilter(qualities)
	args := []string{"-nostdin", "-v", "error", "-xerror", "-y", "-threads", n, "-i", inputPath, "-filter_complex", filter, "-filter_threads", n}
	for i, quality := range qualities {
		dir := filepath.Join(outDir, quality.Name)
		args = append(args, "-map", fmt.Sprintf("[out%d]", i), "-c:v", "libx264", "-pix_fmt", "yuv420p",
			"-threads", n, "-preset", "veryfast", "-crf", quality.CRF, "-maxrate", quality.MaxRate, "-bufsize", quality.BufSize,
			"-force_key_frames", "expr:gte(t,n_forced*4)")
		args = appendAudioArgs(args, meta, quality.AudioBitRate)
		args = append(args, "-f", "hls", "-hls_time", "4", "-hls_playlist_type", "vod", "-hls_flags", "independent_segments",
			"-hls_segment_filename", filepath.Join(dir, "seg_%05d.ts"), filepath.Join(dir, "index.m3u8"))
	}
	_, err := run(ctx, c.binary, args...)
	return err
}

func (c *Client) TranscodeHLS(ctx context.Context, inputPath, outDir string, meta Meta, threads int) ([]Quality, error) {
	qualities := PlannedQualities(meta)
	if len(qualities) == 0 {
		return nil, nil
	}
	if err := c.TranscodeQuality(ctx, inputPath, outDir, meta, qualities[0], threads); err != nil {
		return nil, err
	}
	if err := c.TranscodeLowerQualities(ctx, inputPath, outDir, meta, qualities[1:], threads); err != nil {
		return nil, err
	}
	return qualities, nil
}

func appendAudioArgs(args []string, meta Meta, audioBitRate string) []string {
	if !meta.HasAudio {
		return append(args, "-an")
	}
	if meta.AudioCodec == "aac" && audioBitRate == "128k" {
		return append(args, "-map", "0:a:0", "-c:a", "copy")
	}
	if audioBitRate == "" {
		audioBitRate = "128k"
	}
	return append(args, "-map", "0:a:0", "-c:a", "aac", "-b:a", audioBitRate)
}

func buildSplitFilter(qualities []Quality) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[0:V:0]split=%d", len(qualities))
	for i := range qualities {
		fmt.Fprintf(&b, "[v%d]", i)
	}
	for i, quality := range qualities {
		fmt.Fprintf(&b, ";[v%d]scale=-2:%d[out%d]", i, quality.Height, i)
	}
	return b.String()
}

func run(ctx context.Context, binary string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	output, err := cmd.Output()
	if err == nil {
		return output, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		stderr := strings.TrimSpace(string(exit.Stderr))
		for _, problem := range []string{"invalid data found", "moov atom not found", "error while decoding", "invalid nal unit", "matches no streams"} {
			if strings.Contains(strings.ToLower(stderr), problem) {
				return nil, fmt.Errorf("%w: %s", ErrInvalidMedia, stderr)
			}
		}
		return nil, fmt.Errorf("执行 %s: %w，%s", filepath.Base(binary), err, stderr)
	}
	return nil, fmt.Errorf("执行 %s: %w", filepath.Base(binary), err)
}
