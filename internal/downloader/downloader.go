// Package downloader provides bot utilities for parse requests, download audio or audio info using yt-dlp
package downloader

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type scanResult struct {
	lines []string
	err   error
}

type DownloadRequest struct {
	URL string

	// DownloadSections is passed to yt-dlp as --download-sections value.
	// Format is "[*]start-end" in seconds or HH:MM:SS, e.g. "*0:30-1:00".
	// Empty string means the whole media is downloaded.
	DownloadSections string
}

type audioInfo struct {
	Title     string
	Performer string
	ThumbUrl  string
}

type DownloadedAudio struct {
	Data      []byte // байты m4a-файла
	Title     string // название трека
	Performer string // исполнитель
	Thumbnail []byte // байты обложки (JPEG, до 200 КБ, до 320×320)
}

func Download(input string) (DownloadedAudio, error) {

	request := parseRequest(input)

	data, err := fetchAudio(request)
	if err != nil {
		return DownloadedAudio{}, fmt.Errorf("fetching audio failed: %w", err)
	}

	info, err := fetchInfo(request)
	if err != nil {
		return DownloadedAudio{}, fmt.Errorf("fetching audio info failed: %w", err)
	}

	var thumbnail []byte

	if info.ThumbUrl != "" {
		var err error
		thumbnail, err = fetchThumbnail(info.ThumbUrl)
		if err != nil {
			fmt.Printf("fetching thumbnail failed: %v\n", err)
		}
	}

	return DownloadedAudio{
		Data:      data,
		Title:     info.Title,
		Performer: info.Performer,
		Thumbnail: thumbnail,
	}, nil
}

func fetchCodec(path string) (string, error) {

	cmd := exec.Command("ffprobe",
		"-v", "error",
		"-select_streams", "a:0",
		"-show_entries", "stream=codec_name",
		"-of", "csv=p=0",
		path,
	)

	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("ffprobe failed: %w", err)
	}

	codec := strings.TrimSpace(string(output))

	if codec == "" {
		return "", fmt.Errorf("no audio stream found")
	}

	return codec, nil
}

func fetchAudio(request DownloadRequest) ([]byte, error) {

	// create a temporary directory to store the downloaded file
	tmpDir, err := os.MkdirTemp("", "audio-*")
	if err != nil {
		return nil, fmt.Errorf("cant create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	Args := []string{
		"-f", "bestaudio[ext=m4a]/bestaudio[ext=webm]/bestaudio",
		"-P", tmpDir,
		"--no-playlist",
		"--no-progress",
		"--no-warnings",
	}

	if request.DownloadSections != "" {
		Args = append(Args, "--download-sections", request.DownloadSections)
	}
	Args = append(Args, request.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// command
	cmd := exec.CommandContext(ctx, "yt-dlp", Args...)

	// err buffer
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf

	// download audio

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("cant start download (yt-dlp): %w", err)
	}

	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("download (yt-dlp) failed: %w; stderr: %s", err, errBuf.String())
	}

	// find the downloaded file

	files, err := os.ReadDir(tmpDir)
	if err != nil {
		return nil, fmt.Errorf("cant read temp dir: %w", err)
	}

	if len(files) == 0 {
		return nil, fmt.Errorf("no download files found in temp dir")
	}

	if files[0].IsDir() {
		return nil, fmt.Errorf("downloaded file path was dir")
	}

	var audioPath string
	for _, f := range files {
		if !f.IsDir() && !strings.HasSuffix(f.Name(), ".part") {
			audioPath = filepath.Join(tmpDir, f.Name())
			break
		}
	}
	if audioPath == "" {
		return nil, fmt.Errorf("no audio file")
	}

	// check codec
	codec, err := fetchCodec(audioPath)
	if err != nil {
		return nil, fmt.Errorf("fetching codec failed: %w", err)
	}

	// convert to m4a if needed
	if codec != "aac" {
		var err error
		audioPath, err = ConvertAudio(audioPath)
		if err != nil {
			return nil, fmt.Errorf("cant convert audio: %w", err)
		}
	}

	output, err := os.ReadFile(audioPath)
	if err != nil {
		return nil, fmt.Errorf("cant read audio file: %w", err)
	}

	return output, nil
}

// ConvertAudio converts the audio file to m4a format using ffmpeg,
// returning the path to the converted file
func ConvertAudio(audioFilePath string) (string, error) {

	outputPath := strings.TrimSuffix(audioFilePath, filepath.Ext(audioFilePath)) + ".conv.m4a"

	Args := []string{
		"-i", audioFilePath,
		"-f", "m4a",
		"-c:a", "aac", "-b:a", "192k",
		"-movflags", "+faststart",
		outputPath,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "ffmpeg", Args...)

	var handleErr bytes.Buffer
	cmd.Stderr = &handleErr

	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("handle (ffmpeg) failed: %w; stderr: %s", err, handleErr.String())
	}

	return outputPath, nil
}

func fetchInfo(request DownloadRequest) (audioInfo, error) {

	var info audioInfo

	args := []string{
		"--no-playlist",
		"--no-warnings",
		"--no-progress",
		"--print", "title", // названия трека
		"--print", "uploader", // имени исполнителя
		"--print", "%(thumbnail)s",
		request.URL,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "yt-dlp", args...)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return info, fmt.Errorf("yt-dlp stdout pipe failed: %w", err)
	}

	stderr, err := cmd.StderrPipe()
	if err != nil {
		return info, fmt.Errorf("yt-dlp stderr pipe failed: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return info, fmt.Errorf("yt-dlp start failed: %w", err)
	}

	defer func() { _ = cmd.Process.Kill() }()

	outScanner := bufio.NewScanner(stdout)
	errScanner := bufio.NewScanner(stderr)

	errCh := make(chan scanResult, 1)
	outCh := make(chan scanResult, 1)

	go listenScanner(errCh, errScanner)
	go listenScanner(outCh, outScanner)

	errResult := <-errCh
	outResult := <-outCh

	if err := cmd.Wait(); err != nil {
		return info, fmt.Errorf("yt-dlp: failed: %w; stderr: %s", err, strings.Join(errResult.lines, "\n"))
	}

	if errResult.err != nil {
		return info, fmt.Errorf("yt-dlp stderr read failed: %w", errResult.err)
	}
	if outResult.err != nil {
		return info, fmt.Errorf("yt-dlp stdout read failed: %w", outResult.err)
	}

	if len(outResult.lines) < 3 {
		return info, fmt.Errorf("yt-dlp output is incomplete: %v", outResult.lines)
	}

	info.Title = outResult.lines[0]
	info.Performer = outResult.lines[1]
	info.ThumbUrl = outResult.lines[2]
	return info, nil

}

func fetchThumbnail(url string) ([]byte, error) {

	// Скачивание обложки
	resp, err := http.Get(url)
	if err != nil {
		return nil, fmt.Errorf("fetching thumbnail failed: %w", err)
	}
	defer resp.Body.Close()

	// Проверяем статус ответа
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("fetching thumbnail failed: status %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, 5*1024*1024)) // макс 5 МБ
	if err != nil {
		return nil, fmt.Errorf("reading thumbnail data failed: %w", err)
	}

	//  Обрабатываем через ffmpeg
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	args := []string{
		"-i", "pipe:0",
		"-vf", "scale=320:320:force_original_aspect_ratio=increase,crop=320:320",
		"-q:v", "2",
		"-f", "mjpeg",
		"pipe:1",
	}

	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	cmd.Stdin = bytes.NewReader(data)

	var cmdErr bytes.Buffer
	cmd.Stderr = &cmdErr

	var cmdOut bytes.Buffer
	cmd.Stdout = &cmdOut

	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg failed: %w; stderr: %s", err, cmdErr.String())
	}

	return cmdOut.Bytes(), nil
}

func listenScanner(resultCh chan<- scanResult, scanner *bufio.Scanner) {
	defer close(resultCh)

	var lines []string

	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}

	if err := scanner.Err(); err != nil {
		resultCh <- scanResult{lines: lines, err: err}
		return
	}

	resultCh <- scanResult{lines: lines, err: nil}
}

func parseRequest(input string) DownloadRequest {
	var request DownloadRequest

	for _, arg := range strings.Fields(input) {

		if arg == "" {
			continue
		}

		switch {
		case strings.HasPrefix(arg, "http://"), strings.HasPrefix(arg, "https://"):
			request.URL = arg

		case strings.HasPrefix(arg, "*"):
			request.DownloadSections = arg
		}
	}

	return request
}
