package media

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// ffmpegWith is a computer without a graphics card whose ffmpeg has only these encoders. It
// returns the file with what ffmpeg was asked.
func ffmpegWith(t *testing.T, encoders string) string {
	t.Helper()
	bin := t.TempDir()
	installFakeTool(t, bin, "ffprobe", "exit 1")
	installFakeTool(t, bin, "ffmpeg", `echo "$*" >>"$0.asked"
if [ "$*" = "-hide_banner -encoders" ]; then
  for arg in `+encoders+`; do echo " V....D $arg   H.264"; done
  exit
fi
for arg in "$@"; do
  case "$prev" in
    -c:v) case " copy `+encoders+` " in *" $arg "*) ;; *) echo "Unknown encoder '$arg'" >&2; exit 1 ;; esac ;;
    -hls_segment_filename) echo TS >"$(dirname "$arg")/seg_00000.ts" ;;
  esac
  prev="$arg"
done
[ "$prev" != "pipe:1" ] || echo MP4`)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return filepath.Join(bin, "ffmpeg.asked")
}

func asked(t *testing.T, file, with string) (lines []string) {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		if strings.Contains(line, with) {
			lines = append(lines, line)
		}
	}
	return lines
}

// Fedora's ffmpeg has no libx264, and lists libopenh264 also where only a stand-in for it is
// installed: what counts is that it encodes.
func TestTheEncoderForTheProcessor(t *testing.T) {
	for encoders, want := range map[string]string{"libx264 libopenh264": "libx264", "libopenh264": "libopenh264", "": ""} {
		t.Run(encoders, func(t *testing.T) {
			file, video, cache := ffmpegWith(t, encoders), filepath.Join(t.TempDir(), "film.avi"), t.TempDir()
			if err := os.WriteFile(video, []byte("film"), 0o600); err != nil {
				t.Fatal(err)
			}
			info, _ := os.Stat(video)
			mgr := NewHLSManager(HLSOptions{Devices: &DeviceDetector{drmSysRoot: cache, driDevRoot: cache}})
			t.Cleanup(mgr.Close)

			for _, quality := range []string{"original", "720p", "480p"} {
				var out bytes.Buffer
				started := false
				_, streamErr := StreamVideo(t.Context(), &out, video, "", quality, func() { started = true })
				_, listErr := mgr.PreparePlaylist(cache, "/film.avi", video, quality, "auto", "", info, VideoMetadata{Duration: 4}, nil)
				_, segErr := mgr.EnsureSegment(t.Context(), cache, "/film.avi", video, quality, "auto", "", 0, info, VideoMetadata{}, nil)
				if want == "" {
					if !errors.Is(streamErr, ErrNoEncoder) || !errors.Is(listErr, ErrNoEncoder) || !errors.Is(segErr, ErrNoEncoder) || started {
						t.Fatalf("%s without an encoder: %v, %v, %v, started %v", quality, streamErr, listErr, segErr, started)
					}
				} else if err := errors.Join(streamErr, listErr, segErr); err != nil || out.String() != "MP4\n" || !started {
					t.Fatalf("%s: %v, %q", quality, err, out.String())
				}
			}
			if detail := CPUDevice().Detail; want == "" && !strings.Contains(detail, "cannot") || !strings.Contains(detail, want) || len(detail) > 62 {
				t.Errorf("the choice of the encoder, which has 62 columns for it at 80, says %q", detail)
			}
			if want == "" {
				return
			}
			if looks := asked(t, file, "-encoders"); len(looks) != 1 {
				t.Errorf("looked %d times: %q", len(looks), looks)
			}
			if tried := asked(t, file, "-c:v "+want+" -f null"); len(tried) != map[string]int{"libopenh264": 1}[want] {
				t.Errorf("%s was tried %d times: %q", want, len(tried), tried)
			}
			if used := asked(t, file, "-c:v "+want+" -pix_fmt yuv420p -"); len(used) != 6 {
				t.Errorf("%d of 6 videos are converted with %s: %q", len(used), want, used)
			}
		})
	}
}

// What a look has found counts for everybody: for good, or for a minute when it was not sure.
// An ffmpeg that does not run, as while it is being installed, has said nothing.
func TestTheLookForTheEncoder(t *testing.T) {
	prevProbe, prevLook := hwProbeTimeout, encoderLimit
	t.Cleanup(func() { hwProbeTimeout, encoderLimit = prevProbe, prevLook })
	const list, runs = `echo run >>"$0.runs"
[ "$*" != "-hide_banner -encoders" ] || { echo " V....D %s   H.264"; exit; }
`, "ffmpeg.runs"
	for name, tc := range map[string]struct {
		ffmpeg, want string
		sure         bool
		runs         int
	}{
		"libx264 needs no proof":       {strings.ReplaceAll(list, "%s", "libx264") + "exit 1", "libx264", true, 1},
		"libopenh264 on a slow one":    {strings.ReplaceAll(list, "%s", "libopenh264") + "sleep 0.1", "libopenh264", true, 2},
		"a stand-in for libopenh264":   {strings.ReplaceAll(list, "%s", "libopenh264") + "exit 1", "", false, 2},
		"it does not run":              {`echo run >>"$0.runs"; exit 127`, "libx264", false, 1},
		"a list that never comes":      {`echo run >>"$0.runs"; exec sleep 60`, "libx264", false, 1},
		"neither of the two is in it":  {strings.ReplaceAll(list, "%s", "h264_nvenc"), "", false, 1},
		"another one that is named so": {strings.ReplaceAll(list, "%s", "libx264rgb"), "", false, 1},
	} {
		t.Run(name, func(t *testing.T) {
			hwProbeTimeout, encoderLimit = 20*time.Millisecond, 2*time.Second
			if name == "a list that never comes" {
				encoderLimit = 50 * time.Millisecond
			}
			bin := t.TempDir()
			installFakeTool(t, bin, "ffmpeg", tc.ffmpeg)
			t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
			var all sync.WaitGroup
			for range 5 {
				all.Go(func() {
					if got, err := CPUEncoder(); got != tc.want || errors.Is(err, ErrNoEncoder) != (tc.want == "") {
						t.Errorf("%q %v, want %q", got, err, tc.want)
					}
				})
			}
			all.Wait()
			want := tc.runs
			if name == "it does not run" {
				want = 5
			}
			if looks := len(asked(t, filepath.Join(bin, runs), "run")); looks != want {
				t.Errorf("5 requests ran it %d times, want %d", looks, want)
			}
			if counts := time.Until(cpuEncoder.until); (counts > time.Hour) != tc.sure || !tc.sure && counts > time.Minute {
				t.Errorf("it counts for %v", counts)
			}
			cpuEncoder.until = time.Now().Add(-time.Second) // a minute later
			_, _ = CPUEncoder()
			if looks := len(asked(t, filepath.Join(bin, runs), "run")); looks != want+tc.runs {
				t.Errorf("a minute later nobody looked again")
			}
		})
	}
}

// libopenh264 has options of its own. The limits of the qualities are the same, and as it makes
// no key frame by itself, it is told to: a browser could begin nowhere else.
func TestOptionsOfOpenH264(t *testing.T) {
	limits := map[string]string{"original": "6000k", "720p": "2500k", "480p": "1200k"}
	keyEvery := map[string]string{"stream": " -g 60 ", "hls": " -g 250 "} // the first piece of the stream is waited for
	for quality, limit := range limits {
		if line := strings.Join(BuildStreamArgs("/v.avi", "", quality, "libx264"), " "); !strings.Contains(line, keyEvery["stream"]) {
			t.Errorf("%s: libx264 makes one every 250 pictures by itself: %s", quality, line)
		}
		for way, args := range map[string][]string{
			"stream": BuildStreamArgs("/v.avi", "", quality, "libopenh264"),
			"hls":    buildHLSFFmpegArgs("/v.avi", "/c", quality, Device{Encoder: "libopenh264"}, 0, 0, 80),
		} {
			line := strings.Join(args, " ")
			if !strings.Contains(line, " -c:v libopenh264 -pix_fmt yuv420p -b:v "+limit+" -maxrate "+limit+" ") || !strings.Contains(line, keyEvery[way]) {
				t.Errorf("%s %s: %s", way, quality, line)
			}
			for _, unknown := range []string{"-preset", "-crf", "-sc_threshold"} {
				if strings.Contains(line, unknown) {
					t.Errorf("%s %s: libopenh264 has no %s", way, quality, unknown)
				}
			}
			if way == "hls" && !strings.Contains(line, "-force_key_frames:0 expr:gte(t,n_forced*4)") {
				t.Errorf("%s: a segment needs a key frame at its start: %s", quality, line)
			}
		}
	}
}

// A video that browsers play once it is packed anew needs no encoder.
func TestRepackingNeedsNoEncoder(t *testing.T) {
	ffmpegWith(t, "")
	video := filepath.Join(t.TempDir(), "film.mkv")
	if err := os.WriteFile(video, []byte("film"), 0o600); err != nil {
		t.Fatal(err)
	}
	installFakeTool(t, strings.Split(os.Getenv("PATH"), ":")[0], "ffprobe", `echo '{"streams":[{"codec_type":"video","codec_name":"h264"}]}'`)
	var out bytes.Buffer
	if _, err := StreamVideo(t.Context(), &out, video, "", "original", nil); err != nil || out.String() != "MP4\n" {
		t.Fatalf("%v, %q", err, out.String())
	}
}

// An ffmpeg that ends without a byte is an error, and no empty video.
func TestAnEmptyStreamIsAnError(t *testing.T) {
	ffmpegWith(t, "libx264")
	installFakeTool(t, strings.Split(os.Getenv("PATH"), ":")[0], "ffmpeg", `[ "$1" = "-nostdin" ] || { echo "Invalid data" >&2; exit 1; }`)
	var out bytes.Buffer
	if _, err := StreamVideo(context.Background(), &out, "/film.avi", "", "720p", nil); err == nil || !strings.Contains(err.Error(), "Invalid data") {
		t.Fatalf("an empty stream: %v, %q", err, out.String())
	}
}

// The tools may be installed while the dashboard is open. For some seconds ffmpeg is there then,
// and does not run yet: only what one that runs has said is remembered.
func TestDetectRemembersOnlyAnFFmpegThatRuns(t *testing.T) {
	bin, looks := t.TempDir(), 0
	t.Setenv("PATH", bin)
	d := &DeviceDetector{drmSysRoot: t.TempDir(), driDevRoot: t.TempDir()}
	d.probeFn = func(ffmpeg, encoder, _ string) bool {
		looks++
		return encoder == "nvenc" && exec.Command(ffmpeg).Run() == nil
	}
	for _, step := range []struct {
		ffmpeg, detail string
		devices, looks int
	}{
		{"", "cannot", 1, 0},
		{"echo 'libjack.so.0: cannot open shared object file' >&2; exit 127", "", 1, 1},
		{"echo libopenh264", "libopenh264", 2, 2},
		{"exit 127", "libopenh264", 2, 2},
	} {
		if step.ffmpeg != "" {
			installFakeTool(t, bin, "ffmpeg", step.ffmpeg)
		}
		if devs := d.Detect(); len(devs) != step.devices || !strings.Contains(devs[len(devs)-1].Detail, step.detail) || looks != step.looks {
			t.Fatalf("%q: %d looks, %+v", step.ffmpeg, looks, devs)
		}
	}
}
