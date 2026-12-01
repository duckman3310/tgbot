// Package downloader provides bot utilities for parse requests, download audio or audio info using yt-dlp
package downloader

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const fileLimit = 50 * 1024 * 1024 // 50мб

type scanResult struct {
	lines []string
	err   error
}

type DownloadRequest struct {
	URL  string
	Args []string

	// DownloadSections is passed to yt-dlp as --download-sections value.
	// Format is "[*]start-end" in seconds or HH:MM:SS, e.g. "*0:30-1:00".
	// Empty string means the whole media is downloaded.
	DownloadSections string
}

type DownloadedAudio struct {
	Data      []byte // байты m4a-файла
	Title     string // название трека
	Performer string // исполнитель
	Thumbnail []byte // байты обложки (JPEG, до 200 КБ, до 320×320)
}

func Download(input string) (DownloadedAudio, error) {

	request := parseRequest(input)

	var audio DownloadedAudio

	if err := audio.fetchAudio(request); err != nil {
		return audio, fmt.Errorf("fetching audio failed: %w", err)
	}

	if err := audio.fetchInfo(request); err != nil {
		return audio, fmt.Errorf("fetching audio info failed: %w", err)
	}

	return audio, nil
}

func (audio *DownloadedAudio) fetchAudio(request DownloadRequest) error {

	// Build yt-dlp and ffmpeg arguments
	downloadArgs := []string{
		"-f", "bestaudio[ext=m4a]/bestaudio[ext=mp4]",
		"-o", "-",
		"--no-playlist",
		"--no-progress",
		"--no-warnings",
		"--quiet",
		request.URL,
	}

	handleArgs := []string{
		"-i", "pipe:0",
		"-c:a", "copy",
		"-f", "mp4",
		"-movflags", "frag_keyframe+empty_moov",
		"pipe:1",
	}

	// contexts
	downloadCtx, downloadCancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer downloadCancel()

	handleCtx, handleCancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer handleCancel()

	// commands
	downloadCmd := exec.CommandContext(downloadCtx, "yt-dlp", downloadArgs...)
	handleCmd := exec.CommandContext(handleCtx, "ffmpeg", handleArgs...)

	// err buffers
	var downloadErr bytes.Buffer
	downloadCmd.Stderr = &downloadErr

	var handleErr bytes.Buffer
	handleCmd.Stderr = &handleErr

	// out (audio file) buffer
	var out bytes.Buffer
	handleCmd.Stdout = &out

	// connecting download stdout and handle stdin pipes
	downloadStdout, err := downloadCmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("creating download (yt-dlp) stdout pipe error: %w", err)
	}
	handleCmd.Stdin = downloadStdout

	// start commands (download must starts first)

	if err := downloadCmd.Start(); err != nil {
		return fmt.Errorf("start download (yt-dlp) error: %w", err)
	}

	if err := handleCmd.Start(); err != nil {
		return fmt.Errorf("start handle (ffmpeg) error: %w", err)
	}

	// Wait for both processes to finish
	handleWait := handleCmd.Wait()

	// If ffmpeg fails, cancel the context to kill yt-dlp immediately
	// instead of waiting for timeout.
	if handleWait != nil {
		downloadCancel()
		_ = downloadCmd.Wait()
		return fmt.Errorf("handle (ffmpeg) failed: %w error: %s", handleWait, handleErr.String())
	}

	downloadWait := downloadCmd.Wait()

	if downloadWait != nil {
		return fmt.Errorf("download (yt-dlp) failed: %w error: %s", downloadWait, downloadErr.String())
	}

	audio.Data = out.Bytes()
	return nil
}

func (audio *DownloadedAudio) fetchInfo(request DownloadRequest) error {

	args := []string{
		"--no-playlist",
		"--no-warnings",
		"--no-progress",
		"--print", "title", // названия трека
		"--print", "uploader", // имени исполнителя
		request.URL,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "yt-dlp", args...)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("yt-dlp stdout pipe failed: %w", err)
	}

	stderr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("yt-dlp stderr pipe failed: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("yt-dlp start failed: %w", err)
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
		return fmt.Errorf("yt-dlp: %w; stderr: %s", err, strings.Join(errResult.lines, "\n"))
	}

	if errResult.err != nil {
		return fmt.Errorf("yt-dlp stderr read failed: %w", errResult.err)
	}
	if outResult.err != nil {
		return fmt.Errorf("yt-dlp stdout read failed: %w", outResult.err)
	}

	audio.Title = outResult.lines[0]
	audio.Performer = outResult.lines[1]

	return nil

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
			request.DownloadSections = fmt.Sprintf("--download-sections %s", arg)
		}
	}

	return request
}
