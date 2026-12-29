package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/HugoSmits86/nativewebp"
	. "github.com/JuxtaRYCT/wa/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waMmsRetry"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"google.golang.org/protobuf/proto"
)

// ---- Getting files ----

// part returns what can be downloaded in a message.
func part(m *waE2E.Message) whatsmeow.DownloadableMessage {
	m, _ = unwrap(m)
	switch {
	case m.GetImageMessage() != nil:
		return m.GetImageMessage()
	case m.GetInstantImageMessage() != nil:
		return m.GetInstantImageMessage()
	case m.GetVideoMessage() != nil:
		return m.GetVideoMessage()
	case m.GetInstantVideoMessage() != nil:
		return m.GetInstantVideoMessage()
	case m.GetPtvMessage() != nil:
		return m.GetPtvMessage()
	case m.GetAudioMessage() != nil:
		return m.GetAudioMessage()
	case m.GetDocumentMessage() != nil:
		return m.GetDocumentMessage()
	case m.GetStickerMessage() != nil:
		return m.GetStickerMessage()
	}
	return nil
}

var endings = map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp", "image/gif": ".gif", "video/mp4": ".mp4", "audio/ogg": ".ogg", "audio/mpeg": ".mp3", "audio/mp4": ".m4a", "audio/aac": ".aac", "application/pdf": ".pdf", "application/was": ".was"}

func ending(m *Media) string {
	if e := filepath.Ext(m.Name); e != "" && len(e) < 8 {
		return e
	}
	kind, _, _ := strings.Cut(m.Mime, ";")
	if e := endings[strings.TrimSpace(kind)]; e != "" {
		return e
	}
	if all, _ := mime.ExtensionsByType(kind); len(all) > 0 {
		return all[0]
	}
	return ".bin"
}

// safeName makes a file name out of one that somebody else chose.
func safeName(name string) string {
	name = strings.Map(func(c rune) rune {
		if c < 32 || strings.ContainsRune(`/\:*?"<>|`, c) || c == 127 {
			return '_'
		}
		return c
	}, filepath.Base(name))
	name = strings.TrimLeft(name, ". ")
	if len(name) > 120 {
		name = name[len(name)-120:]
	}
	return name
}

func short(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:6])
}

// download gets the file of a message, once.
func (r *Real) download(ctx context.Context, chat, id string) (string, error) {
	m := r.st.Message(chat, id)
	if m == nil || m.Media == nil {
		return "", errors.New("there is no file in this message")
	}
	if m.Media.Path != "" {
		if _, err := os.Stat(m.Media.Path); err == nil {
			return m.Media.Path, nil
		}
	}
	var raw waE2E.Message
	if err := proto.Unmarshal(r.st.Raw(chat, id), &raw); err != nil {
		return "", err
	}
	file := part(&raw)
	if file == nil {
		return "", errors.New("there is no file in this message")
	}
	dir := filepath.Join(r.st.Dir, "media", short(chat))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := short(id) + ending(m.Media)
	if m.Media.Name != "" {
		name = short(id) + " " + safeName(m.Media.Name)
	}
	path := filepath.Join(dir, name)
	err := r.save(ctx, file, path)
	if errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith403) || errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith404) || errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith410) {
		// WhatsApp deletes files after a while. Your phone can upload them again.
		if err = r.askAgain(ctx, m, &raw, file); err == nil {
			err = r.save(ctx, part(&raw), path)
		}
	}
	if err != nil {
		return "", err
	}
	r.edit(chat, id, func(o *Msg) {
		if o.Media != nil {
			o.Media.Path = path
		}
	})
	if m.Kind == "sticker" { // now it can be sent, too
		s := sha256.Sum256(file.GetFileSHA256())
		keep := filepath.Join(r.st.Dir, "stickers", hex.EncodeToString(s[:16])+".webp")
		if data, err := os.ReadFile(path); err == nil {
			os.MkdirAll(filepath.Dir(keep), 0o700)
			if os.WriteFile(keep, data, 0o600) == nil {
				r.st.DB.Exec(`UPDATE stickers SET path = ? WHERE hash = ?`, keep, hex.EncodeToString(s[:16]))
			}
		}
	}
	r.send(News{Kind: "chat", Chat: chat, ID: id})
	return path, nil
}

func (r *Real) save(ctx context.Context, file whatsmeow.DownloadableMessage, path string) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".part-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = r.cli.DownloadToFile(ctx, file, f); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	quarantine(f.Name())
	return os.Rename(f.Name(), path)
}

func (r *Real) askAgain(ctx context.Context, m *Msg, raw *waE2E.Message, file whatsmeow.DownloadableMessage) error {
	wait := make(chan string, 1)
	r.mu.Lock()
	r.retry[m.ID] = wait
	r.mu.Unlock()
	defer func() { r.mu.Lock(); delete(r.retry, m.ID); r.mu.Unlock() }()
	info := &types.MessageInfo{ID: m.ID, MessageSource: types.MessageSource{Chat: parse(m.KeyChat), Sender: parse(m.KeyBy), IsFromMe: m.Mine, IsGroup: KindOf(m.Chat) == Group}}
	if err := r.cli.SendMediaRetryReceipt(ctx, info, file.GetMediaKey()); err != nil {
		return err
	}
	select {
	case path := <-wait:
		if path == "" {
			return errors.New("your phone does not have this file any more")
		}
		inner, _ := unwrap(raw)
		switch {
		case inner.ImageMessage != nil:
			inner.ImageMessage.DirectPath, inner.ImageMessage.URL = &path, nil
		case inner.VideoMessage != nil:
			inner.VideoMessage.DirectPath, inner.VideoMessage.URL = &path, nil
		case inner.PtvMessage != nil:
			inner.PtvMessage.DirectPath, inner.PtvMessage.URL = &path, nil
		case inner.AudioMessage != nil:
			inner.AudioMessage.DirectPath, inner.AudioMessage.URL = &path, nil
		case inner.DocumentMessage != nil:
			inner.DocumentMessage.DirectPath, inner.DocumentMessage.URL = &path, nil
		case inner.StickerMessage != nil:
			inner.StickerMessage.DirectPath, inner.StickerMessage.URL = &path, nil
		}
		return nil
	case <-time.After(25 * time.Second):
		return errors.New("the file is not on WhatsApp's servers any more, and your phone did not answer")
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Real) retried(e *events.MediaRetry) {
	r.mu.Lock()
	wait := r.retry[e.MessageID]
	r.mu.Unlock()
	if wait == nil {
		return
	}
	path := ""
	var raw waE2E.Message
	if proto.Unmarshal(r.st.Raw(r.canon(e.ChatID), e.MessageID), &raw) == nil && part(&raw) != nil {
		if n, err := whatsmeow.DecryptMediaRetryNotification(e, part(&raw).GetMediaKey()); err == nil && n.GetResult() == waMmsRetry.MediaRetryNotification_SUCCESS {
			path = n.GetDirectPath()
		}
	}
	select {
	case wait <- path:
	default:
	}
}

// ---- Profile pictures ----

func (r *Real) avatarPath(jid string) string {
	return filepath.Join(r.st.Dir, "avatars", short(jid)+".jpg")
}

// avatar gets a profile picture: small ones are kept for three days.
func (r *Real) avatar(ctx context.Context, jid string, full bool) (string, error) {
	path := r.avatarPath(jid)
	if full {
		path = strings.TrimSuffix(path, ".jpg") + "-full.jpg"
	}
	if f, err := os.Stat(path); err == nil && time.Since(f.ModTime()) < 72*time.Hour {
		if f.Size() == 0 {
			return "", nil // has none
		}
		return path, nil
	}
	os.MkdirAll(filepath.Dir(path), 0o700)
	url := ""
	if c := r.st.Channel(jid); c != nil {
		meta, err := r.cli.GetNewsletterInfo(ctx, parse(jid))
		if err != nil {
			return "", err
		}
		if url = meta.ThreadMeta.Preview.URL; url == "" && meta.ThreadMeta.Preview.DirectPath != "" {
			url = "https://mmg.whatsapp.net" + meta.ThreadMeta.Preview.DirectPath
		}
	} else {
		info, err := r.cli.GetProfilePictureInfo(ctx, parse(jid), &whatsmeow.GetProfilePictureParams{Preview: !full})
		if errors.Is(err, whatsmeow.ErrProfilePictureNotSet) || errors.Is(err, whatsmeow.ErrProfilePictureUnauthorized) || (err == nil && info == nil) {
			return "", os.WriteFile(path, nil, 0o600)
		} else if err != nil {
			return "", err
		}
		url = info.URL
	}
	if url == "" {
		return "", os.WriteFile(path, nil, 0o600)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil || res.StatusCode != 200 {
		return "", fmt.Errorf("profile picture: %s", res.Status)
	}
	return path, os.WriteFile(path, data, 0o600)
}

// ---- Preparing files to send ----

type prepared struct {
	kind    string
	data    []byte
	mime    string
	w, h    int
	seconds int
	thumb   []byte
	wave    []byte
	name    string
	moves   bool
}

// kindOfFile guesses how a file is sent.
func kindOfFile(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".heic", ".bmp", ".tif", ".tiff":
		return "image"
	case ".gif":
		return "gif"
	case ".mp4", ".mov", ".m4v", ".webm", ".mkv", ".3gp":
		return "video"
	case ".mp3", ".m4a", ".ogg", ".opus", ".wav", ".aac", ".flac":
		return "audio"
	}
	return "file"
}

func run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if _, err := exec.LookPath(name); err != nil {
		return nil, fmt.Errorf("%s is needed for this. Install it with: brew install ffmpeg", name)
	}
	var out, problems bytes.Buffer
	c := exec.CommandContext(ctx, name, args...)
	c.Stdout, c.Stderr = &out, &problems
	if err := c.Run(); err != nil {
		text := strings.TrimSpace(problems.String())
		if i := strings.LastIndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		}
		return nil, fmt.Errorf("%s: %s", name, text)
	}
	return out.Bytes(), nil
}

// Prepare turns a file into what WhatsApp wants. hd keeps more pixels.
func prepare(ctx context.Context, path, kind string, hd bool) (*prepared, error) {
	f, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if f.IsDir() {
		return nil, errors.New("this is a folder")
	}
	if f.Size() > 2<<30 {
		return nil, errors.New("WhatsApp takes files up to 2 GB")
	}
	if kind == "" {
		kind = kindOfFile(path)
	}
	p := &prepared{kind: kind, name: filepath.Base(path)}
	tmp, err := os.MkdirTemp("", "wa-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	switch kind {
	case "image":
		img, err := openImage(ctx, path, tmp)
		if err != nil {
			return nil, err
		}
		edge := 1600
		if hd {
			edge = 4096
		}
		img = flat(fit(img, edge))
		p.w, p.h, p.mime = img.Bounds().Dx(), img.Bounds().Dy(), "image/jpeg"
		p.data, p.thumb = asJPEG(img, 86), asJPEG(fit(img, 96), 60)
	case "sticker":
		if strings.ToLower(filepath.Ext(path)) == ".webp" {
			if p.data, err = os.ReadFile(path); err != nil {
				return nil, err
			}
			p.moves = bytes.Contains(p.data[:min(64, len(p.data))], []byte("ANIM"))
		} else {
			var frames []image.Image
			if p.moves = kindOfFile(path) != "image"; p.moves {
				if _, err = run(ctx, "ffmpeg", "-v", "error", "-y", "-i", path, "-t", "3", "-r", "8", "-vf", "scale=512:512:force_original_aspect_ratio=decrease", filepath.Join(tmp, "f%03d.png")); err != nil {
					return nil, err
				}
				all, _ := filepath.Glob(filepath.Join(tmp, "f*.png"))
				for _, f := range all {
					if img, err := openImage(ctx, f, tmp); err == nil {
						frames = append(frames, img)
					}
				}
			} else if img, err := openImage(ctx, path, tmp); err != nil {
				return nil, err
			} else {
				frames = []image.Image{img}
			}
			if len(frames) == 0 {
				return nil, errors.New("there is no picture in this file")
			}
			if p.data, err = webpOf(frames, p.moves); err != nil {
				return nil, err
			}
		}
		p.w, p.h, p.mime = 512, 512, "image/webp"
	case "video", "gif", "note":
		out := filepath.Join(tmp, "v.mp4")
		edge := "848"
		if hd {
			edge = "1920"
		}
		filter := "scale='min(" + edge + ",iw)':'min(" + edge + ",ih)':force_original_aspect_ratio=decrease:force_divisible_by=2,format=yuv420p"
		if kind == "note" {
			filter = "crop='min(iw,ih)':'min(iw,ih)',scale=480:480,format=yuv420p"
		}
		args := []string{"-v", "error", "-y", "-i", path, "-vf", filter, "-c:v", "libx264", "-preset", "veryfast", "-crf", "25", "-movflags", "+faststart"}
		if kind == "gif" {
			args = append(args, "-an")
		} else {
			args = append(args, "-c:a", "aac", "-b:a", "128k")
		}
		if _, err := run(ctx, "ffmpeg", append(args, out)...); err != nil {
			return nil, err
		}
		if p.data, err = os.ReadFile(out); err != nil {
			return nil, err
		}
		p.mime, p.seconds = "video/mp4", duration(ctx, out)
		if size, err := run(ctx, "ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=width,height", "-of", "csv=p=0:s=x", out); err == nil {
			fmt.Sscanf(strings.TrimSpace(string(size)), "%dx%d", &p.w, &p.h)
		}
		if still, err := run(ctx, "ffmpeg", "-v", "error", "-i", out, "-frames:v", "1", "-vf", "scale=320:-2", "-f", "mjpeg", "pipe:1"); err == nil {
			p.thumb = still
		}
	case "voice":
		out := filepath.Join(tmp, "v.ogg")
		if _, err := run(ctx, "ffmpeg", "-v", "error", "-y", "-i", path, "-vn", "-ac", "1", "-ar", "48000", "-c:a", "libopus", "-b:a", "32k", "-application", "voip", out); err != nil {
			return nil, err
		}
		if p.data, err = os.ReadFile(out); err != nil {
			return nil, err
		}
		p.mime, p.seconds, p.wave = "audio/ogg; codecs=opus", max(1, duration(ctx, out)), Wave(ctx, out)
	case "audio":
		if p.data, err = os.ReadFile(path); err != nil {
			return nil, err
		}
		if p.mime = mime.TypeByExtension(strings.ToLower(filepath.Ext(path))); p.mime == "" || strings.HasPrefix(p.mime, "audio/x-") {
			p.mime = map[string]string{".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".ogg": "audio/ogg; codecs=opus", ".opus": "audio/ogg; codecs=opus", ".wav": "audio/wav", ".aac": "audio/aac", ".flac": "audio/flac"}[strings.ToLower(filepath.Ext(path))]
		}
		p.seconds = duration(ctx, path)
	default:
		p.kind = "file"
		if p.data, err = os.ReadFile(path); err != nil {
			return nil, err
		}
		if p.mime = mime.TypeByExtension(strings.ToLower(filepath.Ext(path))); p.mime == "" {
			p.mime = http.DetectContentType(p.data)
		}
		if kindOfFile(path) == "image" {
			if img, err := openImage(ctx, path, tmp); err == nil {
				p.thumb = asJPEG(flat(fit(img, 96)), 60)
			}
		}
	}
	return p, nil
}

func duration(ctx context.Context, path string) int {
	out, err := run(ctx, "ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", path)
	if err != nil {
		return 0
	}
	s, _ := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	return int(math.Round(s))
}

// Wave measures how loud a recording is, in 64 steps from 0 to 100.
func Wave(ctx context.Context, path string) []byte {
	pcm, err := run(ctx, "ffmpeg", "-v", "error", "-i", path, "-ac", "1", "-ar", "8000", "-f", "s16le", "pipe:1")
	if err != nil || len(pcm) < 256 {
		return nil
	}
	out := make([]byte, 64)
	step, top := len(pcm)/2/64, 1.0
	levels := make([]float64, 64)
	for i := range levels {
		sum := 0.0
		for n := 0; n < step; n++ {
			v := float64(int16(binary.LittleEndian.Uint16(pcm[(i*step+n)*2:])))
			sum += v * v
		}
		levels[i] = math.Sqrt(sum / float64(step))
		top = max(top, levels[i])
	}
	for i, l := range levels {
		out[i] = byte(l / top * 100)
	}
	return out
}

func openImage(ctx context.Context, path, tmp string) (image.Image, error) {
	if f, err := os.Open(path); err == nil {
		defer f.Close()
		if img, _, err := image.Decode(f); err == nil {
			return upright(img, path), nil
		}
	}
	out := filepath.Join(tmp, "i.png") // HEIC and other formats Go doesn't know
	if _, err := exec.LookPath("sips"); err == nil {
		if _, err := run(ctx, "sips", "-s", "format", "png", path, "--out", out); err != nil {
			return nil, err
		}
	} else if _, err := run(ctx, "ffmpeg", "-v", "error", "-y", "-i", path, "-frames:v", "1", out); err != nil {
		return nil, err
	}
	f, err := os.Open(out)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	return img, err
}

// upright turns photos the way the camera noted it.
func upright(img image.Image, path string) image.Image {
	data, err := os.ReadFile(path)
	if err != nil {
		return img
	}
	way := orientation(data)
	if way < 2 || way > 8 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if way >= 5 {
		w, h = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			X, Y := x, y
			switch way {
			case 2:
				X = w - 1 - x
			case 3:
				X, Y = w-1-x, h-1-y
			case 4:
				Y = h - 1 - y
			case 5:
				X, Y = y, x
			case 6:
				X, Y = w-1-y, x
			case 7:
				X, Y = w-1-y, h-1-x
			case 8:
				X, Y = y, h-1-x
			}
			out.Set(X, Y, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out
}

func orientation(d []byte) int {
	for i := 2; i+4 < len(d) && d[0] == 0xff && d[1] == 0xd8 && d[i] == 0xff; {
		size := int(binary.BigEndian.Uint16(d[i+2:]))
		if d[i+1] == 0xe1 && i+18 < len(d) && string(d[i+4:i+8]) == "Exif" {
			t := d[i+10 : min(len(d), i+2+size)]
			var order binary.ByteOrder = binary.BigEndian
			if len(t) < 8 {
				return 0
			}
			if string(t[:2]) == "II" {
				order = binary.LittleEndian
			}
			at := int(order.Uint32(t[4:]))
			if at+2 > len(t) {
				return 0
			}
			for n := 0; n < int(order.Uint16(t[at:])) && at+2+n*12+12 <= len(t); n++ {
				if e := t[at+2+n*12:]; order.Uint16(e) == 0x0112 {
					return int(order.Uint16(e[8:]))
				}
			}
			return 0
		}
		i += 2 + size
	}
	return 0
}

func fit(img image.Image, edge int) image.Image {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if w <= edge && h <= edge {
		return img
	}
	if w > h {
		w, h = edge, max(1, h*edge/w)
	} else {
		w, h = max(1, w*edge/h), edge
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(out, out.Bounds(), img, img.Bounds(), xdraw.Src, nil)
	return out
}

func flat(img image.Image) image.Image { // JPEG has no transparency
	out := image.NewRGBA(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
	draw.Draw(out, out.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Over)
	return out
}

func asJPEG(img image.Image, quality int) []byte {
	var b bytes.Buffer
	jpeg.Encode(&b, img, &jpeg.Options{Quality: quality})
	return b.Bytes()
}

// upload sends a prepared file to WhatsApp and builds the message around it.
func (r *Real) upload(ctx context.Context, chat string, p *prepared, caption string, once bool) (*waE2E.Message, string, error) {
	kind := map[string]whatsmeow.MediaType{"image": whatsmeow.MediaImage, "sticker": whatsmeow.MediaImage, "video": whatsmeow.MediaVideo, "gif": whatsmeow.MediaVideo, "note": whatsmeow.MediaVideo, "audio": whatsmeow.MediaAudio, "voice": whatsmeow.MediaAudio, "file": whatsmeow.MediaDocument}[p.kind]
	var up whatsmeow.UploadResponse
	var err error
	if KindOf(chat) == Channel {
		up, err = r.cli.UploadNewsletter(ctx, p.data, kind)
	} else {
		up, err = r.cli.Upload(ctx, p.data, kind)
	}
	if err != nil {
		return nil, "", err
	}
	text := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	number := func(n int) *uint32 { return proto.Uint32(uint32(n)) }
	size, at := proto.Uint64(up.FileLength), proto.Int64(now())
	var m *waE2E.Message
	switch p.kind {
	case "image":
		m = &waE2E.Message{ImageMessage: &waE2E.ImageMessage{URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: size, MediaKeyTimestamp: at,
			Mimetype: &p.mime, Caption: text(caption), Width: number(p.w), Height: number(p.h), JPEGThumbnail: p.thumb}}
	case "video", "gif", "note":
		v := &waE2E.VideoMessage{URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: size, MediaKeyTimestamp: at,
			Mimetype: &p.mime, Caption: text(caption), Width: number(p.w), Height: number(p.h), Seconds: number(p.seconds), JPEGThumbnail: p.thumb, StreamingSidecar: up.StreamingSidecar}
		if p.kind == "note" {
			m = &waE2E.Message{PtvMessage: v}
		} else {
			if p.kind == "gif" {
				v.GifPlayback = proto.Bool(true)
			}
			m = &waE2E.Message{VideoMessage: v}
		}
	case "audio", "voice":
		m = &waE2E.Message{AudioMessage: &waE2E.AudioMessage{URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: size, MediaKeyTimestamp: at,
			Mimetype: &p.mime, Seconds: number(p.seconds), PTT: proto.Bool(p.kind == "voice"), Waveform: p.wave, StreamingSidecar: up.StreamingSidecar}}
	case "sticker":
		m = &waE2E.Message{StickerMessage: &waE2E.StickerMessage{URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: size, MediaKeyTimestamp: at,
			Mimetype: &p.mime, Width: number(p.w), Height: number(p.h), IsAnimated: proto.Bool(p.moves)}}
	default:
		m = &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: size, MediaKeyTimestamp: at,
			Mimetype: &p.mime, FileName: &p.name, Title: &p.name, Caption: text(caption), JPEGThumbnail: p.thumb}}
		if caption != "" {
			m = &waE2E.Message{DocumentWithCaptionMessage: &waE2E.FutureProofMessage{Message: m}}
		}
	}
	if once && (p.kind == "image" || p.kind == "video" || p.kind == "voice") {
		switch {
		case m.ImageMessage != nil:
			m.ImageMessage.ViewOnce = proto.Bool(true)
		case m.VideoMessage != nil:
			m.VideoMessage.ViewOnce = proto.Bool(true)
		case m.AudioMessage != nil:
			m.AudioMessage.ViewOnce = proto.Bool(true)
		}
		m = &waE2E.Message{ViewOnceMessageV2: &waE2E.FutureProofMessage{Message: m}}
	}
	return m, up.Handle, nil
}

func crop(img image.Image, edge int) image.Image { // a square from the middle
	b := img.Bounds()
	side := min(b.Dx(), b.Dy())
	from := image.Rect(0, 0, side, side).Add(b.Min).Add(image.Pt((b.Dx()-side)/2, (b.Dy()-side)/2))
	out := image.NewRGBA(image.Rect(0, 0, edge, edge))
	xdraw.CatmullRom.Scale(out, out.Bounds(), img, from, xdraw.Src, nil)
	return out
}

func writePNG(path string, img image.Image) {
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err == nil {
		png.Encode(f, img)
		f.Close()
	}
}

// webpOf makes a sticker of 512 x 512. Phones only show small files: 100 KB, or 500 KB when
// it moves. So colors and size are reduced until it fits.
func webpOf(frames []image.Image, moves bool) ([]byte, error) {
	limit := 100 << 10
	if moves {
		limit = 500 << 10
	}
	var data []byte
	for _, try := range []struct {
		edge int
		bits uint
	}{{512, 8}, {512, 5}, {512, 4}, {400, 4}, {320, 4}, {240, 3}, {160, 3}} {
		ani := &nativewebp.Animation{}
		for _, f := range frames {
			b := f.Bounds()
			k := min(float64(try.edge)/float64(b.Dx()), float64(try.edge)/float64(b.Dy()))
			w, h := max(1, int(float64(b.Dx())*k)), max(1, int(float64(b.Dy())*k))
			small := image.NewNRGBA(image.Rect(0, 0, w, h))
			xdraw.CatmullRom.Scale(small, small.Bounds(), f, b, xdraw.Src, nil)
			if try.bits < 8 { // fewer colors
				step := 255 / float64(int(1)<<try.bits-1)
				for i, v := range small.Pix {
					small.Pix[i] = uint8(math.Round(math.Round(float64(v)/step) * step))
				}
			}
			out := image.NewNRGBA(image.Rect(0, 0, 512, 512))
			W, H := w*512/try.edge, h*512/try.edge
			xdraw.NearestNeighbor.Scale(out, image.Rect((512-W)/2, (512-H)/2, (512-W)/2+W, (512-H)/2+H), small, small.Bounds(), xdraw.Src, nil)
			ani.Images = append(ani.Images, out)
			ani.Durations = append(ani.Durations, 125)
			ani.Disposals = append(ani.Disposals, 1)
		}
		var b bytes.Buffer
		var err error
		if moves {
			err = nativewebp.EncodeAll(&b, ani, nil)
		} else {
			err = nativewebp.Encode(&b, ani.Images[0], nil)
		}
		if err != nil {
			return nil, err
		}
		if data = b.Bytes(); len(data) <= limit {
			break
		}
	}
	return data, nil
}
