package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"unicode/utf8"
)

const pcmMinute = 16000 * 2 * 60

var dictationSlot = make(chan struct{}, 1)
var languageTag = regexp.MustCompile("^[a-zA-Z]{2,3}(-[a-zA-Z0-9]{1,8}){0,4}$")

// Only accept mono signed PCM16, avoiding arbitrary media decoders. Neither
// recording nor transcript is written to a conversation or to disk.
func dictateWAV(q request) ([]byte, error) {
	if !uuid.MatchString(q.ID) || len(q.Files) != 1 || q.Files[0].Name != "voice.pcm" || !languageTag.MatchString(q.Text) {
		return nil, errors.New("Invalid dictation request.")
	}
	data := q.Files[0].Data
	if len(data) < 6400 || len(data) > pcmMinute || len(data)%2 != 0 {
		return nil, errors.New("Record between 0.2 and 60 seconds.")
	}
	wav := make([]byte, 44+len(data))
	copy(wav, "RIFF....WAVEfmt ....\x01\x00\x01\x00........\x02\x00\x10\x00data....")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(data)+36))
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint32(wav[24:], 16000)
	binary.LittleEndian.PutUint32(wav[28:], 32000)
	binary.LittleEndian.PutUint32(wav[40:], uint32(len(data)))
	copy(wav[44:], data)
	return wav, nil
}

func (s *service) dictate(ctx context.Context, q request, online bool) (object, error) {
	wav, err := dictateWAV(q)
	if err != nil {
		return nil, err
	}
	select {
	case dictationSlot <- struct{}{}:
		defer func() { <-dictationSlot }()
	default:
		return nil, errors.New("Computer is already transcribing. Try again shortly.")
	}
	var text string
	if online {
		text, err = chatGPTDictation(ctx, s.questionPipe, q.ID, wav)
	} else {
		text, err = localDictation(ctx, wav, q.Text)
	}
	if err != nil {
		return nil, err
	}
	return object{"text": text}, nil
}

func localDictation(ctx context.Context, wav []byte, language string) (string, error) {
	var cmd *exec.Cmd
	exe, model := os.Getenv("CODIREX_WHISPER_EXE"), os.Getenv("CODIREX_WHISPER_MODEL")
	python := os.Getenv("CODIREX_WHISPER_PYTHON")
	if python != "" {
		if !filepath.IsAbs(python) || !filepath.IsAbs(model) || exe != "" {
			return "", errors.New("Check the faster-whisper Python and model paths on the computer.")
		}
		cmd = exec.CommandContext(ctx, python, "-I", "-X", "utf8", "-c", fasterWhisper, model)
		cmd.Env = append(os.Environ(), "HF_HUB_OFFLINE=1", "TRANSFORMERS_OFFLINE=1", "HF_HUB_DISABLE_TELEMETRY=1")
	} else if exe != "" || model != "" {
		if !filepath.IsAbs(exe) || !filepath.IsAbs(model) {
			return "", errors.New("Set both whisper.cpp paths on the computer.")
		}
		cmd = exec.CommandContext(ctx, exe, "-m", model, "-nt", "-np", "-l", "auto", "-f", "-")
	} else {
		shell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
		cmd = exec.CommandContext(ctx, shell, "-NoProfile", "-NonInteractive", "-Command", windowsDictation)
		cmd.Env = append(os.Environ(), "CODIREX_LANGUAGE="+language)
	}
	cmd.Stdin = bytes.NewReader(wav)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", errors.New("Dictation cancelled or timed out.")
	}
	if err != nil {
		if python == "" && exe == "" && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 12 {
			return "", errors.New("Install Windows speech recognition for " + language + " or configure local Whisper on the computer.")
		}
		return "", errors.New("Local transcription failed. Check the computer’s offline speech engine.")
	}
	text := strings.TrimSpace(string(out))
	if text == "" || !utf8.ValidString(text) || len(text) > 64000 {
		return "", errors.New("No usable speech detected.")
	}
	return text, nil
}

const fasterWhisper = `
import os, pathlib, sys
model = pathlib.Path(sys.argv[1])
if not all((model / f).is_file() for f in ('model.bin', 'tokenizer.json', 'config.json')):
    raise ValueError('Local model files required')
torch_lib = pathlib.Path(sys.prefix) / 'Lib/site-packages/torch/lib'
if torch_lib.is_dir():
    dll_path = os.add_dll_directory(str(torch_lib))
    os.environ['PATH'] = str(torch_lib) + os.pathsep + os.environ['PATH']
import ctranslate2, numpy
from faster_whisper import WhisperModel
cuda = ctranslate2.get_cuda_device_count() > 0
recognizer = WhisperModel(str(model), device='cuda' if cuda else 'cpu',
    compute_type='int8_float16' if cuda else 'int8', cpu_threads=4, local_files_only=True)
pcm = numpy.frombuffer(sys.stdin.buffer.read(), dtype='<i2', offset=44)
segments, _ = recognizer.transcribe(pcm.astype(numpy.float32) / 32768, beam_size=1, vad_filter=True)
print(''.join(segment.text for segment in segments).strip())
`

const windowsDictation = `
$ErrorActionPreference='Stop'
Add-Type -AssemblyName System.Speech
[Console]::OutputEncoding=New-Object Text.UTF8Encoding($false)
$recognizers=[System.Speech.Recognition.SpeechRecognitionEngine]::InstalledRecognizers()
$selected=$recognizers|Where-Object {$_.Culture.Name -eq $env:CODIREX_LANGUAGE}|Select-Object -First 1
if(!$selected){$selected=$recognizers|Where-Object {$_.Culture.TwoLetterISOLanguageName -eq $env:CODIREX_LANGUAGE.Split('-')[0]}|Select-Object -First 1}
if(!$selected){exit 12}
$engine=[System.Speech.Recognition.SpeechRecognitionEngine]::new($selected)
try {
 $stream=[IO.MemoryStream]::new()
 [Console]::OpenStandardInput().CopyTo($stream)
 $stream.Position=0
 $engine.LoadGrammar([System.Speech.Recognition.DictationGrammar]::new())
 $engine.SetInputToWaveStream($stream)
 while($null -ne ($phrase=$engine.Recognize([TimeSpan]::FromSeconds(60)))){[Console]::WriteLine($phrase.Text)}
} finally {$engine.Dispose()}
`
