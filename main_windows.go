//go:build windows

package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"mime"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

const (
	appTitle            = "Flux Studio AI 2.1 – Chat Edition"
	wmDestroy           = 0x0002
	wmSize              = 0x0005
	wmCommand           = 0x0111
	wmSetFont           = 0x0030
	wmAppUpdate         = 0x8001
	wmAppLog            = 0x8002
	wmAppAutoGenerate   = 0x8003
	wmAppPreview        = 0x8004
	wsOverlapped        = 0x00CF0000
	wsVisible           = 0x10000000
	wsChild             = 0x40000000
	wsTabStop           = 0x00010000
	wsBorder            = 0x00800000
	wsVScroll           = 0x00200000
	wsHScroll           = 0x00100000
	esMultiline         = 0x0004
	esAutoVScroll       = 0x0040
	esWantReturn        = 0x1000
	esReadOnly          = 0x0800
	bsPushButton        = 0x00000000
	cbDropDownList      = 0x0003
	cbAddString         = 0x0143
	cbSetCurSel         = 0x014E
	cbGetCurSel         = 0x0147
	mfString            = 0x0000
	mfChecked           = 0x0008
	tpmReturnCmd        = 0x0100
	wmNull              = 0x0000
	modelMenuBase       = 1200
	emSetSel            = 0x00B1
	emScrollCaret       = 0x00B7
	stmSetImage         = 0x0172
	imageBitmap         = 0
	ssBitmap            = 0x000E
	ofNFileMustExist    = 0x00001000
	ofNPathMustExist    = 0x00000800
	ofNNoChangeDir      = 0x00000008
	ofNExplorer         = 0x00080000
	idInstallEngine     = 1001
	idInstallChat       = 1002
	idInstallImage      = 1003
	idCheckGPU          = 1004
	idModelSelect       = 1005
	idResolution        = 1006
	idPickImage         = 1007
	idClearImage        = 1008
	idSendChat          = 1009
	idGenerate          = 1010
	idLog               = 1011
	idStatus            = 1012
	idChatHistory       = 1013
	idChatInput         = 1014
	idSourcePreview     = 1016
	idOutputPreview     = 1017
	idOpenOutput        = 1018
	idOpenLast          = 1019
	idClearChat         = 1020
	idImagePath         = 1021
	idGPUInfo           = 1022
	idModelInfo         = 1023
	idRuntimeInfo       = 1024
	idChatLamp          = 1025
	idImageLamp         = 1026
	idDebugSave         = 1027
	wmTimer             = 0x0113
	wmCtlColorStatic    = 0x0138
	colorGreen          = 0x0000A000
	previewRefreshTimer = 2
)

var (
	user32               = syscall.NewLazyDLL("user32.dll")
	gdi32                = syscall.NewLazyDLL("gdi32.dll")
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	comdlg32             = syscall.NewLazyDLL("comdlg32.dll")
	shell32              = syscall.NewLazyDLL("shell32.dll")
	procRegCls           = user32.NewProc("RegisterClassExW")
	procCreate           = user32.NewProc("CreateWindowExW")
	procDefProc          = user32.NewProc("DefWindowProcW")
	procShow             = user32.NewProc("ShowWindow")
	procUpdate           = user32.NewProc("UpdateWindow")
	procGetMsg           = user32.NewProc("GetMessageW")
	procTrans            = user32.NewProc("TranslateMessage")
	procDispatch         = user32.NewProc("DispatchMessageW")
	procPost             = user32.NewProc("PostMessageW")
	procSend             = user32.NewProc("SendMessageW")
	procSetText          = user32.NewProc("SetWindowTextW")
	procGetText          = user32.NewProc("GetWindowTextW")
	procGetTextLen       = user32.NewProc("GetWindowTextLengthW")
	procEnable           = user32.NewProc("EnableWindow")
	procPostQuit         = user32.NewProc("PostQuitMessage")
	procLoadCursor       = user32.NewProc("LoadCursorW")
	procLoadIcon         = user32.NewProc("LoadIconW")
	procMoveWindow       = user32.NewProc("MoveWindow")
	procGetWindowRect    = user32.NewProc("GetWindowRect")
	procCreatePopupMenu  = user32.NewProc("CreatePopupMenu")
	procAppendMenu       = user32.NewProc("AppendMenuW")
	procTrackPopupMenu   = user32.NewProc("TrackPopupMenu")
	procDestroyMenu      = user32.NewProc("DestroyMenu")
	procOpenFile         = comdlg32.NewProc("GetOpenFileNameW")
	procSaveFile         = comdlg32.NewProc("GetSaveFileNameW")
	procSetTimer         = user32.NewProc("SetTimer")
	procKillTimer        = user32.NewProc("KillTimer")
	procShellExecute     = shell32.NewProc("ShellExecuteW")
	procDiskSpace        = kernel32.NewProc("GetDiskFreeSpaceExW")
	procDeleteObject     = gdi32.NewProc("DeleteObject")
	procCreateDIBSection = gdi32.NewProc("CreateDIBSection")
	procGetDC            = user32.NewProc("GetDC")
	procReleaseDC        = user32.NewProc("ReleaseDC")
	procGetClientRect    = user32.NewProc("GetClientRect")
	procInvalidateRect   = user32.NewProc("InvalidateRect")
	procGetModuleHandle  = kernel32.NewProc("GetModuleHandleW")
	procRtlMoveMemory    = kernel32.NewProc("RtlMoveMemory")

	mainHWND                                                              uintptr
	controls                                                              = map[int]uintptr{}
	bitmapHandles                                                         = map[int]uintptr{}
	pendingPreviewMu                                                      sync.Mutex
	pendingPreviews                                                       = map[int]string{}
	appRoot, modelDir, engineDir, chatEngineDir, cliPath, llamaServerPath string
	referencePathFile                                                     string
	lastOutput, selectedImage                                             string
	busy                                                                  bool
	stateMu                                                               sync.Mutex
	uiStatus, uiLog                                                       string
	logFile                                                               string
	logMu                                                                 sync.Mutex
	wndProcCallback                                                       uintptr
	chatMu                                                                sync.Mutex
	chatCmd                                                               *exec.Cmd
	chatDone                                                              chan struct{}
	chatPort                                                              int
	chatReady                                                             bool
	chatMessages                                                          []apiMessage
	chatTranscript                                                        string
	currentPrompt                                                         string
	selectedModel                                                         int
	uiGPUInfo                                                             string
	chatLampHWND, imageLampHWND                                           uintptr
)

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	SmallIcon  uintptr
}
type point struct{ X, Y int32 }
type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}
type rect struct{ Left, Top, Right, Bottom int32 }
type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}
type bitmapInfo struct {
	Header bitmapInfoHeader
	Colors [1]uint32
}
type openFileName struct {
	StructSize    uint32
	HwndOwner     uintptr
	HInstance     uintptr
	Filter        *uint16
	CustomFilter  *uint16
	MaxCustFilter uint32
	FilterIndex   uint32
	File          *uint16
	MaxFile       uint32
	FileTitle     *uint16
	MaxFileTitle  uint32
	InitialDir    *uint16
	Title         *uint16
	Flags         uint32
	FileOffset    uint16
	FileExtension uint16
	DefExt        *uint16
	CustData      uintptr
	Hook          uintptr
	TemplateName  *uint16
	ReservedPtr   uintptr
	Reserved      uint32
	FlagsEx       uint32
}

type githubRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
		Size int64  `json:"size"`
	} `json:"assets"`
}
type modelFile struct {
	Name, URL string
	MinSize   int64
}
type imageModel struct {
	Name, Note                  string
	Files                       []modelFile
	Diffusion, LLM, VAE, Vision string
	Steps                       int
	CFG, Sigmas                 string
	NeedsVision                 bool
}
type apiMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}
type chatContentPart struct {
	Type     string        `json:"type"`
	Text     string        `json:"text,omitempty"`
	ImageURL *chatImageURL `json:"image_url,omitempty"`
}
type chatImageURL struct {
	URL string `json:"url"`
}
type chatRequest struct {
	Model       string       `json:"model"`
	Messages    []apiMessage `json:"messages"`
	Temperature float64      `json:"temperature"`
	MaxTokens   int          `json:"max_tokens"`
	Stream      bool         `json:"stream"`
}
type chatResponse struct {
	Choices []struct {
		Message apiMessage `json:"message"`
	} `json:"choices"`
}

const (
	chatModelFile           = "Qwen3.5-9B-IQ4_XS-5.2GB.gguf"
	chatModelURL            = "https://huggingface.co/nace-ai/Qwen3.5-9B-GGUF/resolve/main/Qwen3.5-9B-IQ4_XS-5.2GB.gguf?download=true"
	chatModelMin      int64 = 5_000_000_000
	chatProjectorFile       = "mmproj-bf16.gguf"
	chatProjectorURL        = "https://huggingface.co/nace-ai/Qwen3.5-9B-GGUF/resolve/main/mmproj-bf16.gguf?download=true"
	chatProjectorMin  int64 = 900_000_000
	// llama.cpp --fit-target is the free-memory margin in MiB. On a 16-GiB
	// card this targets about 5 GiB for model + context + compute; mmproj stays CPU-side.
	chatVRAMFreeTarget = "11264"
	imageVRAMTarget    = "5.75"
	appBuildLabel      = "REWORK V5.2 FIXED-REFERENCE · AUTO-IMAGE · DIBSECTION PREVIEWS"
	chatImageMaxBytes  = 20 * 1024 * 1024
	chatSystemPrompt   = `Du bist Flux Studio, der lokale Assistent für Bildgenerierung und Bildbearbeitung. Antworte auf Deutsch und führe ein natürliches Gespräch. Verwende das vom Nutzer ausgewählte Eingabebild als feste, unveränderte Referenz. Ein neu erzeugtes Ergebnis ersetzt dieses Eingabebild niemals automatisch. Folgeaufträge beziehen sich standardmäßig weiterhin auf die feste Eingabereferenz; nur wenn der Nutzer ausdrücklich ein anderes Bild auswählt, ändert sich die Referenz. Eine konkrete Anweisung zu Farben, Palette, Licht, Hintergrund, Stil, Motiv, Details oder Komposition ist ein ausführbarer Bildauftrag – nicht nur ein Gesprächsthema. Sage kurz, was du verstanden hast, und gib dann zwingend den maschinenlesbaren Bildauftrag aus. Nur reine Wissensfragen, Statusfragen oder ausdrückliche Gesprächswünsche beantworten, ohne ein Bild zu erzeugen. Frage nur nach, wenn eine Information für die Umsetzung wirklich unverzichtbar ist.

Bei jeder konkreten Bildgenerierung oder Bildänderung muss die Antwort am Ende exakt diesen Block enthalten:
[BILDAUFTRAG]
A concise, complete, directly executable English image prompt. Describe the requested image or edit, subject, composition, palette, lighting and style. For edits, preserve the current image's identity, framing, pose and composition unless the user explicitly asks to change them. Apply the user's latest requested changes; do not merely describe them.
[/BILDAUFTRAG]
Keine Ausnahmen für Farb- oder Stilkorrekturen. Schreibe innerhalb des Blocks ausschließlich den ausführbaren englischen Prompt.`
	imagePromptSystem = `Du bist der Bildprompt-Compiler von Flux Studio. Wandle den letzten konkreten Nutzerwunsch und den bisherigen Gesprächskontext in einen direkt ausführbaren englischen Bildprompt um. Das ausdrücklich ausgewählte Eingabebild ist die feste Referenz und bleibt über mehrere Generierungen hinweg unverändert. Neu erzeugte Ergebnisse ersetzen die Eingabereferenz nicht. Wenn ein Eingabebild vorhanden ist, formuliere eine Bildbearbeitung auf Basis genau dieses Bildes und bewahre Motividentität, Bildausschnitt und Komposition, außer der Nutzer verlangt etwas anderes. Übersetze alle Änderungswünsche präzise; füge keine unaufgeforderten Änderungen hinzu. Antworte ausschließlich mit diesem Format und ohne Erläuterung:
[BILDAUFTRAG]
English executable image prompt, 80–180 words.
[/BILDAUFTRAG]`
)

var imageModels = []imageModel{
	{
		Name: "FLUX.2 Klein 9B Q4_0", Note: "9B-Distilled · 4 Schritte · Text-zu-Bild und Referenzbearbeitung",
		Diffusion: "flux-2-klein-9b-Q4_0.gguf", LLM: "Qwen3-8B-Q4_K_S.gguf", VAE: "flux2_ae.safetensors", Steps: 4, CFG: "1.0",
		Files: []modelFile{
			{"flux-2-klein-9b-Q4_0.gguf", "https://huggingface.co/leejet/FLUX.2-klein-9B-GGUF/resolve/main/flux-2-klein-9b-Q4_0.gguf?download=true", 5_400_000_000},
			{"Qwen3-8B-Q4_K_S.gguf", "https://huggingface.co/unsloth/Qwen3-8B-GGUF/resolve/main/Qwen3-8B-Q4_K_S.gguf?download=true", 4_700_000_000},
			{"flux2_ae.safetensors", "https://huggingface.co/nvidia/PiD/resolve/d40ee0aa66876b6f258348b12b6e6b0b8b2ac21f/checkpoints/flux2_ae.safetensors?download=true", 320_000_000},
		},
	},
	{
		Name: "FLUX.2 Klein Base 9B Q4_0", Note: "9B-Foundation-Modell · 20 Schritte · mehr kreative Kontrolle",
		Diffusion: "flux-2-klein-base-9b-Q4_0.gguf", LLM: "Qwen3-8B-Q4_K_S.gguf", VAE: "flux2_ae.safetensors", Steps: 20, CFG: "4.0",
		Files: []modelFile{
			{"flux-2-klein-base-9b-Q4_0.gguf", "https://huggingface.co/leejet/FLUX.2-klein-base-9B-GGUF/resolve/main/flux-2-klein-base-9b-Q4_0.gguf?download=true", 5_400_000_000},
			{"Qwen3-8B-Q4_K_S.gguf", "https://huggingface.co/unsloth/Qwen3-8B-GGUF/resolve/main/Qwen3-8B-Q4_K_S.gguf?download=true", 4_700_000_000},
			{"flux2_ae.safetensors", "https://huggingface.co/nvidia/PiD/resolve/d40ee0aa66876b6f258348b12b6e6b0b8b2ac21f/checkpoints/flux2_ae.safetensors?download=true", 320_000_000},
		},
	},
	{
		Name: "Qwen-Image 2.1 Turbo Q5_0", Note: "Qwen-Bildmodell · 8 Schritte · Vision-gestützte Bildbearbeitung",
		Diffusion: "qwen_image_2.1-Q5_0.gguf", LLM: "Qwen3VL-8B-Instruct-Q4_K_M.gguf", VAE: "qwen_image_2.1_vae_bf16.safetensors", Vision: "mmproj-Qwen3VL-8B-Instruct-Q8_0.gguf", Steps: 8, CFG: "1.0", Sigmas: "qwen-image-2.1-turbo", NeedsVision: true,
		Files: []modelFile{
			{"qwen_image_2.1-Q5_0.gguf", "https://huggingface.co/leejet/Qwen-Image-2.1-GGUF/resolve/main/qwen_image_2.1-Q5_0.gguf?download=true", 4_950_000_000},
			{"Qwen3VL-8B-Instruct-Q4_K_M.gguf", "https://huggingface.co/Qwen/Qwen3-VL-8B-Instruct-GGUF/resolve/main/Qwen3VL-8B-Instruct-Q4_K_M.gguf?download=true", 4_900_000_000},
			{"mmproj-Qwen3VL-8B-Instruct-Q8_0.gguf", "https://huggingface.co/Qwen/Qwen3-VL-8B-Instruct-GGUF/resolve/main/mmproj-Qwen3VL-8B-Instruct-Q8_0.gguf?download=true", 730_000_000},
			{"qwen_image_2.1_vae_bf16.safetensors", "https://huggingface.co/Comfy-Org/Qwen-Image-2.1/resolve/main/vae/qwen_image_2.1_vae_bf16.safetensors?download=true", 650_000_000},
		},
	},
}

func main() {
	runtime.LockOSThread()
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		home, _ := os.UserHomeDir()
		local = filepath.Join(home, "AppData", "Local")
	}
	appRoot = filepath.Join(local, "FluxStudio")
	referencePathFile = filepath.Join(appRoot, "selected-reference.txt")
	engineDir = filepath.Join(appRoot, "image-engine")
	chatEngineDir = filepath.Join(appRoot, "chat-engine")
	modelDir = filepath.Join(appRoot, "models")
	logFile = filepath.Join(appRoot, "logs", "FluxStudio.log")
	for _, d := range []string{appRoot, engineDir, chatEngineDir, modelDir, filepath.Dir(logFile)} {
		_ = os.MkdirAll(d, 0755)
	}
	logToFile("\r\n--- Flux Studio AI startet " + time.Now().Format(time.RFC3339) + " ---\r\n")
	defer func() {
		if r := recover(); r != nil {
			s := fmt.Sprintf("Unerwarteter Programmfehler: %v\r\nProtokoll: %s", r, logFile)
			logToFile(s + "\r\n")
			showStartupError(appTitle, s)
		}
	}()
	cliPath = locateExecutable(engineDir, "sd-cli.exe")
	llamaServerPath = locateExecutable(chatEngineDir, "llama-server.exe")
	lastOutput = findLatestImage(outputDir())
	selectedImage = loadSelectedReference() // Restore the explicitly selected input reference, never the latest output.
	if !initUI() {
		return
	}
}

func showStartupError(title, body string) {
	t, _ := syscall.UTF16PtrFromString(title)
	b, _ := syscall.UTF16PtrFromString(body)
	user32.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(b)), uintptr(unsafe.Pointer(t)), 0x10)
}
func logToFile(s string) {
	if logFile == "" {
		return
	}
	logMu.Lock()
	defer logMu.Unlock()
	_ = os.MkdirAll(filepath.Dir(logFile), 0755)
	f, e := os.OpenFile(logFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if e != nil {
		return
	}
	_, _ = f.WriteString(s)
	_ = f.Close()
}
func win32LastError() uintptr { r, _, _ := kernel32.NewProc("GetLastError").Call(); return r }

func initUI() bool {
	className, _ := syscall.UTF16PtrFromString("FluxStudioMainWindow")
	title, _ := syscall.UTF16PtrFromString(appTitle)
	cursor, _, _ := procLoadCursor.Call(0, 32512)
	inst, _, _ := procGetModuleHandle.Call(0)
	icon, _, _ := procLoadIcon.Call(inst, 1)
	wndProcCallback = syscall.NewCallback(wndProc)
	wc := wndClassEx{Size: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: wndProcCallback, Instance: inst, Icon: icon, SmallIcon: icon, Cursor: cursor, Background: 6, ClassName: className}
	if r, _, _ := procRegCls.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		e := fmt.Sprintf("Fensterklasse konnte nicht registriert werden (Win32 %d)", win32LastError())
		logToFile(e + "\r\n")
		showStartupError(appTitle, e)
		return false
	}
	hwnd, _, _ := procCreate.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)), uintptr(wsOverlapped), 60, 40, 1480, 1000, 0, 0, inst, 0)
	if hwnd == 0 {
		e := fmt.Sprintf("Fenster konnte nicht erstellt werden (Win32 %d)", win32LastError())
		showStartupError(appTitle, e)
		return false
	}
	mainHWND = hwnd
	createControls()
	procShow.Call(hwnd, 1)
	procUpdate.Call(hwnd)
	schedulePreviewRefresh()
	procSetTimer.Call(hwnd, 1, 2000, 0)
	updateRuntimeIndicators()
	logToFile("Hauptfenster erfolgreich erstellt.\r\n")
	if locateExecutable(engineDir, "sd-cli.exe") != "" {
		go detectGPUInfo()
	} else {
		setGPUInfo("GPU: Bildengine noch nicht installiert | VRAM-Ziele Bild 5,75 GiB / Chat ca. 5,0 GiB")
	}
	var m msg
	for {
		r, _, _ := procGetMsg.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) == -1 {
			logToFile(fmt.Sprintf("GetMessage fehlgeschlagen: %d\r\n", win32LastError()))
			return false
		}
		if int32(r) == 0 {
			break
		}
		procTrans.Call(uintptr(unsafe.Pointer(&m)))
		procDispatch.Call(uintptr(unsafe.Pointer(&m)))
	}
	return true
}

func wndProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	switch message {
	case wmCommand:
		id := int(wParam & 0xffff)
		switch id {
		case idInstallEngine:
			startInstallEngine()
		case idInstallChat:
			startInstallChat()
		case idInstallImage:
			startInstallSelectedImageModel()
		case idCheckGPU:
			checkGPU()
		case idPickImage:
			pickImage()
		case idClearImage:
			selectedImage = ""
			saveSelectedReference("")
			setText(idImagePath, "Kein Eingabebild ausgewählt.")
			setPreview(idSourcePreview, "")
			setStatus("Eingabebild entfernt. Der nächste Lauf erzeugt ein neues Bild.")
		case idSendChat:
			sendChat()
		case idGenerate:
			startGenerate()
		case idOpenOutput:
			openFolder()
		case idOpenLast:
			openLastImage()
		case idClearChat:
			clearChat()
		case idModelSelect:
			showModelMenu()
		case idDebugSave:
			saveDebugLog()
		}
		return 0
	case wmCtlColorStatic:
		if uintptr(lParam) == chatLampHWND {
			color := uintptr(0x00808080) // grau: nicht bereit
			if chatInstallState() == "vollständig installiert" {
				color = colorGreen
			}
			gdi32.NewProc("SetTextColor").Call(wParam, color)
			return 5 // TRANSPARENT background
		}
		if uintptr(lParam) == imageLampHWND {
			color := uintptr(0x00808080)
			if selectedModel >= 0 && selectedModel < len(imageModels) && modelReady(imageModels[selectedModel]) {
				color = colorGreen
			}
			gdi32.NewProc("SetTextColor").Call(wParam, color)
			return 5
		}
	case wmTimer:
		if wParam == previewRefreshTimer {
			procKillTimer.Call(hwnd, previewRefreshTimer)
			refreshPreviews()
		} else {
			updateRuntimeIndicators()
		}
		return 0
	case wmSize:
		w := int(uint16(lParam & 0xffff))
		h := int(uint16((lParam >> 16) & 0xffff))
		if w > 0 && h > 0 {
			layoutControls(w, h)
			schedulePreviewRefresh()
		}
		return 0
	case wmAppUpdate:
		stateMu.Lock()
		s, gpu := uiStatus, uiGPUInfo
		stateMu.Unlock()
		setText(idStatus, s)
		updateRuntimeIndicators()
		if gpu != "" {
			setText(idGPUInfo, gpu)
		}
		return 0
	case wmAppLog:
		stateMu.Lock()
		s := uiLog
		stateMu.Unlock()
		setText(idLog, s)
		if controls[idLog] != 0 {
			procSend.Call(controls[idLog], emSetSel, ^uintptr(0), ^uintptr(0))
			procSend.Call(controls[idLog], emScrollCaret, 0, 0)
		}
		return 0
	case wmAppAutoGenerate:
		// This message is posted only after sendChat has released its busy lock.
		startGenerate()
		return 0
	case wmAppPreview:
		id := int(wParam)
		pendingPreviewMu.Lock()
		path, ok := pendingPreviews[id]
		delete(pendingPreviews, id)
		pendingPreviewMu.Unlock()
		if ok {
			setPreview(id, path)
		}
		return 0
	case wmDestroy:
		stopChatServer()
		for id, h := range bitmapHandles {
			if h != 0 {
				procDeleteObject.Call(h)
				delete(bitmapHandles, id)
			}
		}
		procPostQuit.Call(0)
		return 0
	}
	r, _, _ := procDefProc.Call(hwnd, uintptr(message), wParam, lParam)
	return r
}

func createControls() {
	font, _, _ := gdi32.NewProc("GetStockObject").Call(17)
	add := func(id int, cls, text string, style uintptr) uintptr {
		c, _ := syscall.UTF16PtrFromString(cls)
		t, _ := syscall.UTF16PtrFromString(text)
		h, _, _ := procCreate.Call(0, uintptr(unsafe.Pointer(c)), uintptr(unsafe.Pointer(t)), wsChild|wsVisible|style, 0, 0, 10, 10, mainHWND, uintptr(id), 0, 0)
		if h != 0 {
			if id != 0 {
				controls[id] = h
			} else if titleHWND == 0 {
				titleHWND = h
			} else {
				labelHWNDs = append(labelHWNDs, h)
			}
			procSend.Call(h, wmSetFont, font, 1)
		}
		return h
	}
	label := func(text string) { add(0, "STATIC", text, 0) }
	label("FLUX STUDIO AI 2.1   |   REWORK V5.2   |   3 BILDMODELLE")
	add(idModelSelect, "BUTTON", "BILDGENERATOR AUSWÄHLEN …", wsTabStop|bsPushButton)
	add(idInstallEngine, "BUTTON", "Bildengine installieren", wsTabStop|bsPushButton)
	add(idInstallChat, "BUTTON", "Qwen3.5 Chat installieren (~6,1 GB)", wsTabStop|bsPushButton)
	add(idInstallImage, "BUTTON", "Bildmodell herunterladen", wsTabStop|bsPushButton)
	add(idCheckGPU, "BUTTON", "Vulkan prüfen", wsTabStop|bsPushButton)
	add(idGPUInfo, "STATIC", "GPU: Vulkan-Gerät wird ermittelt …", 0)
	add(idRuntimeInfo, "STATIC", "RAM: wird ermittelt …", 0)
	chatLampHWND = add(idChatLamp, "STATIC", "● Chatmodell: nicht installiert", 0)
	imageLampHWND = add(idImageLamp, "STATIC", "● Bildmodell: nicht installiert", 0)
	add(idModelInfo, "STATIC", "Bildmodell: FLUX.2 Klein 9B Q4_0 · noch nicht installiert", 0)
	add(idStatus, "STATIC", "Status: Noch nicht eingerichtet.", 0)
	label("KI-Unterhaltung")
	add(idChatHistory, "EDIT", "Willkommen bei Flux Studio 2.1 – V5.2.\r\n\r\nSprich ganz normal mit dem FLUX-Assistenten. Fragen beantwortet er im Chat. Konkrete Bildwünsche setzt er automatisch um. Das ausgewählte Eingabebild bleibt dabei als feste Referenz erhalten; neue Ergebnisse erscheinen separat unter Letztes Ergebnis.", wsBorder|wsVScroll|esMultiline|esAutoVScroll|esReadOnly)
	label("Deine Nachricht")
	add(idChatInput, "EDIT", "", wsBorder|wsVScroll|esMultiline|esAutoVScroll|esWantReturn|wsTabStop)
	add(idSendChat, "BUTTON", "Nachricht senden", wsTabStop|bsPushButton)
	add(idClearChat, "BUTTON", "Chat leeren", wsTabStop|bsPushButton)
	label("Eingabebild")
	add(idSourcePreview, "STATIC", "Noch kein Eingabebild", wsBorder|ssBitmap)
	label("Letztes Ergebnis")
	add(idOutputPreview, "STATIC", "Noch kein Bild erzeugt", wsBorder|ssBitmap)
	add(idPickImage, "BUTTON", "Bild auswählen …", wsTabStop|bsPushButton)
	add(idClearImage, "BUTTON", "Eingabebild entfernen", wsTabStop|bsPushButton)
	add(idImagePath, "STATIC", "Kein Eingabebild ausgewählt.", 0)
	label("Ausgabegröße")
	add(idResolution, "COMBOBOX", "", wsTabStop|cbDropDownList)
	for _, s := range []string{"768 × 768", "1024 × 1024", "1024 × 768", "768 × 1024", "1280 × 832", "832 × 1280"} {
		p, _ := syscall.UTF16PtrFromString(s)
		procSend.Call(controls[idResolution], cbAddString, 0, uintptr(unsafe.Pointer(p)))
	}
	procSend.Call(controls[idResolution], cbSetCurSel, 1, 0)
	add(idGenerate, "BUTTON", "Bild jetzt generieren / bearbeiten", wsTabStop|bsPushButton)
	add(idOpenLast, "BUTTON", "Letztes Bild öffnen", wsTabStop|bsPushButton)
	add(idOpenOutput, "BUTTON", "Ausgabeordner öffnen", wsTabStop|bsPushButton)
	label("Protokoll / technische Diagnose")
	add(idLog, "EDIT", "", wsBorder|wsVScroll|esMultiline|esAutoVScroll|esReadOnly)
	add(idDebugSave, "BUTTON", "Debug-Protokoll speichern …", wsTabStop|bsPushButton)
	selectedModel = 0
	if selectedImage != "" {
		setText(idImagePath, selectedImage)
	}
	// Das letzte Ergebnis bleibt eine Ausgabe und wird nicht automatisch als Eingabebild übernommen.
	setText(idStatus, "Bereit. Installiere Bildengine, Chatmodell und mindestens einen Bildgenerator.")
	appendLog("Flux Studio AI 2.1 / REWORK V5.2 FIXED-REFERENCE gestartet. Qwen3.5 führt natürliche Gespräche; erkannte Bildänderungen werden automatisch in Bildaufträge übersetzt und direkt ausgeführt. Vorschau via DIBSection. GPU: AMD Vulkan.\r\n")
	updateSelectedModelStatus()
	layoutControls(1480, 1000)
}

func layoutControls(w, h int) {
	const margin = 22
	top := 18
	rightW := int(float64(w-3*margin) * 0.34)
	leftW := w - 3*margin - rightW
	leftX := margin
	rightX := margin + leftW + margin
	move := func(id, x, y, cw, ch int) {
		if v := controls[id]; v != 0 {
			procMoveWindow.Call(v, uintptr(x), uintptr(y), uintptr(cw), uintptr(ch), 1)
		}
	}
	// Two-row header: detected GPU on row one; generous model selector and actions on row two.
	if titleHWND != 0 {
		procMoveWindow.Call(titleHWND, uintptr(margin), uintptr(top), uintptr(390), uintptr(28), 1)
	}
	move(idGPUInfo, margin+405, top+2, w-2*margin-405, 26)
	move(idRuntimeInfo, margin, top+28, 330, 22)
	move(idChatLamp, margin+340, top+28, 310, 22)
	move(idImageLamp, margin+660, top+28, 360, 22)
	rowY := top + 62
	move(idModelSelect, margin, rowY+1, 310, 32)
	x := margin + 322
	move(idInstallEngine, x, rowY+1, 145, 32)
	x += 153
	move(idInstallChat, x, rowY+1, 230, 32)
	x += 238
	move(idInstallImage, x, rowY+1, 205, 32)
	x += 213
	move(idCheckGPU, x, rowY+1, 112, 32)
	// Model status and current operation each get a full-width line so the
	// selected model and the separate chat/image budgets remain readable.
	move(idModelInfo, margin, rowY+38, w-2*margin, 22)
	move(idStatus, margin, rowY+62, w-2*margin, 24)
	bodyY := top + 162
	bodyH := h - bodyY - 230
	if bodyH < 360 {
		bodyH = 360
	}
	// One conversation pane and one composer; remove the duplicate-looking prompt editor.
	chatInputH := 72
	chatHistoryH := bodyH - 122
	if chatHistoryH < 180 {
		chatHistoryH = 180
		chatInputH = maxInt(56, bodyH-24-26-chatHistoryH)
	}
	chatInputY := bodyY + 24 + chatHistoryH + 26
	move(idChatHistory, leftX, bodyY+24, leftW, chatHistoryH)
	move(idChatInput, leftX, chatInputY, leftW-230, chatInputH)
	move(idSendChat, leftX+leftW-218, chatInputY+2, 104, 34)
	move(idClearChat, leftX+leftW-108, chatInputY+2, 108, 34)
	// Two stacked previews in the right column.
	previewH := (bodyH - 72) / 2
	move(idSourcePreview, rightX, bodyY+24, rightW, previewH)
	move(idOutputPreview, rightX, bodyY+24+previewH+42, rightW, previewH)
	// Labels are separate STATIC controls tracked in a queue.
	if len(labelHWNDs) >= 4 {
		moveHandle(labelHWNDs[0], leftX, bodyY, leftW, 20)
		moveHandle(labelHWNDs[1], leftX, chatInputY-22, leftW, 20)
		moveHandle(labelHWNDs[2], rightX, bodyY, rightW, 20)
		moveHandle(labelHWNDs[3], rightX, bodyY+24+previewH+22, rightW, 20)
	}
	bottomY := h - 208
	move(idPickImage, margin, bottomY, 160, 32)
	move(idClearImage, margin+168, bottomY, 170, 32)
	move(idImagePath, margin+350, bottomY+6, leftW-350, 24)
	move(idResolution, margin, bottomY+42, 155, 125)
	move(idGenerate, margin+166, bottomY+40, 300, 36)
	move(idOpenLast, margin+476, bottomY+40, 170, 36)
	move(idOpenOutput, margin+654, bottomY+40, 190, 36)
	if len(labelHWNDs) >= 6 {
		moveHandle(labelHWNDs[4], margin, bottomY+14, 150, 20)
	}
	logY := h - 112
	move(idLog, margin, logY, w-2*margin-210, 88)
	move(idDebugSave, w-margin-200, logY+22, 200, 36)
	if len(labelHWNDs) >= 6 {
		moveHandle(labelHWNDs[5], margin, logY-22, 250, 20)
	}
}

var titleHWND uintptr
var labelHWNDs []uintptr

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func moveHandle(h uintptr, x, y, w, z int) {
	if h != 0 {
		procMoveWindow.Call(h, uintptr(x), uintptr(y), uintptr(w), uintptr(z), 1)
	}
}

func appendChat(role, content string) {
	stamp := time.Now().Format("15:04")
	var prefix string
	if role == "user" {
		prefix = "DU"
	} else {
		prefix = "FLUX-ASSISTENT"
	}
	chatTranscript += "\r\n" + prefix + "  ·  " + stamp + "\r\n" + strings.TrimSpace(content) + "\r\n"
	if len(chatTranscript) > 70000 {
		chatTranscript = chatTranscript[len(chatTranscript)-70000:]
	}
	setText(idChatHistory, chatTranscript)
	if controls[idChatHistory] != 0 {
		procSend.Call(controls[idChatHistory], emSetSel, ^uintptr(0), ^uintptr(0))
		procSend.Call(controls[idChatHistory], emScrollCaret, 0, 0)
	}
}
func clearChat() {
	chatMessages = nil
	chatTranscript = ""
	currentPrompt = ""
	setText(idChatHistory, "Der Chat wurde geleert. Beschreibe deinen nächsten Bildauftrag.")
}
func appendLog(s string) {
	stateMu.Lock()
	uiLog += s
	if len(uiLog) > 22000 {
		uiLog = uiLog[len(uiLog)-22000:]
	}
	stateMu.Unlock()
	logToFile(s)
	if mainHWND != 0 {
		procPost.Call(mainHWND, wmAppLog, 0, 0)
	}
}
func setStatus(s string) {
	stateMu.Lock()
	uiStatus = s
	stateMu.Unlock()
	if mainHWND != 0 {
		procPost.Call(mainHWND, wmAppUpdate, 0, 0)
	}
}
func setText(id int, s string) {
	if h := controls[id]; h != 0 {
		p, _ := syscall.UTF16PtrFromString(s)
		procSetText.Call(h, uintptr(unsafe.Pointer(p)))
	}
}
func textOf(id int) string {
	h := controls[id]
	if h == 0 {
		return ""
	}
	n, _, _ := procGetTextLen.Call(h)
	b := make([]uint16, int(n)+1)
	if len(b) > 1 {
		procGetText.Call(h, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	}
	return syscall.UTF16ToString(b)
}
func selectedCombo(id int) int {
	h := controls[id]
	if h == 0 {
		return 0
	}
	r, _, _ := procSend.Call(h, cbGetCurSel, 0, 0)
	return int(r)
}
func showMessage(title, body string) {
	t, _ := syscall.UTF16PtrFromString(title)
	b, _ := syscall.UTF16PtrFromString(body)
	user32.NewProc("MessageBoxW").Call(mainHWND, uintptr(unsafe.Pointer(b)), uintptr(unsafe.Pointer(t)), 0x40)
}
func setActionsEnabled(on bool) {
	for _, id := range []int{idInstallEngine, idInstallChat, idInstallImage, idCheckGPU, idModelSelect, idPickImage, idClearImage, idSendChat, idGenerate, idOpenLast, idOpenOutput, idClearChat, idResolution} {
		if h := controls[id]; h != 0 {
			procEnable.Call(h, boolToUintptr(on))
		}
	}
}
func boolToUintptr(v bool) uintptr {
	if v {
		return 1
	}
	return 0
}
func beginBusy() bool {
	stateMu.Lock()
	defer stateMu.Unlock()
	if busy {
		return false
	}
	busy = true
	setActionsEnabled(false)
	return true
}
func endBusy() { stateMu.Lock(); busy = false; stateMu.Unlock(); setActionsEnabled(true) }

func updateSelectedModelStatus() {
	if selectedModel < 0 || selectedModel >= len(imageModels) {
		selectedModel = 0
	}
	m := imageModels[selectedModel]
	state := "noch nicht installiert"
	if modelReady(m) {
		state = "installiert"
	}
	setText(idModelSelect, "Bildmodell wählen: "+strings.TrimSuffix(m.Name, " Q4_0")+"  ▾")
	chatState := chatInstallState()
	setText(idModelInfo, "Ausgewähltes Bildmodell: "+m.Name+" · "+state+" | Chatmodell: Qwen3.5 9B · "+chatState)
	if chatState == "vollständig installiert" {
		setText(idChatLamp, "● Sprachmodell: installiert / bereit")
	} else {
		setText(idChatLamp, "● Sprachmodell: "+chatState)
	}
	if modelReady(m) {
		setText(idImageLamp, "● Bildmodell: "+m.Name+" · bereit")
	} else {
		setText(idImageLamp, "● Bildmodell: "+m.Name+" · nicht installiert")
	}
	setStatus("Bildmodell: " + m.Name + " — " + m.Note + ". Chatmodell: " + chatState + ". VRAM-Ziele: Bild 5,75 GiB; Chat ca. 5,0 GiB. AMD Vulkan.")
}

func chatInstallState() string {
	modelPath := filepath.Join(modelDir, chatModelFile)
	projPath := filepath.Join(modelDir, chatProjectorFile)
	if st, err := os.Stat(modelPath); err != nil || st.Size() < chatModelMin {
		return "Modell nicht installiert"
	}
	if st, err := os.Stat(projPath); err != nil || st.Size() < chatProjectorMin {
		return "Bildmodul fehlt"
	}
	if locateExecutable(chatEngineDir, "llama-server.exe") == "" {
		return "Chat-Engine fehlt"
	}
	if locateExecutable(chatEngineDir, "ggml-vulkan.dll") == "" {
		return "Vulkan-Backend fehlt"
	}
	return "vollständig installiert"
}

func showModelMenu() {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		appendLog("FEHLER: Windows-Modellmenü konnte nicht erstellt werden.\r\n")
		return
	}
	defer procDestroyMenu.Call(menu)
	for i, m := range imageModels {
		label := fmt.Sprintf("%d. %s", i+1, m.Name)
		if modelReady(m) {
			label += "    [installiert]"
		} else {
			label += "    [Download verfügbar]"
		}
		flags := uintptr(mfString)
		if i == selectedModel {
			flags |= mfChecked
		}
		p, _ := syscall.UTF16PtrFromString(label)
		procAppendMenu.Call(menu, flags, uintptr(modelMenuBase+i), uintptr(unsafe.Pointer(p)))
	}
	var r rect
	if h := controls[idModelSelect]; h != 0 {
		procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	}
	chosen, _, _ := procTrackPopupMenu.Call(menu, tpmReturnCmd, uintptr(r.Left), uintptr(r.Bottom), 0, mainHWND, 0)
	procPost.Call(mainHWND, wmNull, 0, 0)
	idx := int(chosen) - modelMenuBase
	if idx >= 0 && idx < len(imageModels) {
		selectedModel = idx
		updateSelectedModelStatus()
		appendLog("Bildmodell ausgewählt: " + imageModels[idx].Name + " (3 Profile sind in dieser Version verfügbar)\r\n")
	}
}
func modelReady(m imageModel) bool {
	for _, f := range m.Files {
		st, e := os.Stat(filepath.Join(modelDir, f.Name))
		if e != nil || st.Size() < f.MinSize {
			return false
		}
	}
	return true
}
func startInstallEngine() {
	if !beginBusy() {
		return
	}
	go func() {
		defer endBusy()
		if existing := locateExecutable(engineDir, "sd-cli.exe"); existing != "" {
			cliPath = existing
			setStatus("Bildengine ist bereits installiert: " + existing)
			appendLog("Bildengine bereits vorhanden; vorhandene Version wird weiterverwendet.\r\n")
			return
		}
		setStatus("Lade Windows-Vulkan-Bildengine …")
		if err := installEngine(); err != nil {
			setStatus("Bildengine-Installation fehlgeschlagen.")
			appendLog("FEHLER Bildengine: " + err.Error() + "\r\n")
			return
		}
		cliPath = locateExecutable(engineDir, "sd-cli.exe")
		if cliPath == "" {
			setStatus("sd-cli.exe fehlt nach dem Entpacken.")
			return
		}
		setStatus("Bildengine installiert. Wähle jetzt ein Bildmodell.")
		appendLog("stable-diffusion.cpp Vulkan-Engine installiert: " + cliPath + "\r\n")
		detectGPUInfo()
	}()
}
func startInstallSelectedImageModel() {
	if !beginBusy() {
		return
	}
	idx := selectedModel
	if idx < 0 || idx >= len(imageModels) {
		idx = 0
	}
	selectedModel = idx
	m := imageModels[idx]
	go func() {
		defer endBusy()
		if locateExecutable(engineDir, "sd-cli.exe") == "" {
			setStatus("Zuerst die Bildengine installieren.")
			appendLog("Bildmodell-Download abgebrochen: sd-cli.exe fehlt.\r\n")
			return
		}
		if modelReady(m) {
			setStatus(m.Name + " ist bereits installiert.")
			showMessage("Modell vorhanden", m.Name+" ist bereits vollständig installiert.")
			return
		}
		free := freeDiskBytes(appRoot)
		need := int64(2_400_000_000) // safety margin for the model download and temporary files
		for _, f := range m.Files {
			if st, e := os.Stat(filepath.Join(modelDir, f.Name)); e == nil && st.Size() >= f.MinSize {
				continue
			}
			need += f.MinSize
		}
		if free > 0 && free < need {
			setStatus(fmt.Sprintf("Zu wenig Speicherplatz. Für %s werden mindestens %.1f GB frei benötigt.", m.Name, float64(need)/1e9))
			return
		}
		for i, f := range m.Files {
			target := filepath.Join(modelDir, f.Name)
			if st, e := os.Stat(target); e == nil && st.Size() >= f.MinSize {
				appendLog(f.Name + " bereits vorhanden; übersprungen.\r\n")
				continue
			}
			setStatus(fmt.Sprintf("%s – Komponente %d/%d: %s", m.Name, i+1, len(m.Files), f.Name))
			appendLog("Download: " + f.Name + "\r\n")
			if err := downloadFile(f.URL, target, func(done, total int64) {
				if total > 0 {
					setStatus(fmt.Sprintf("Lade %s: %.2f / %.2f GB", f.Name, float64(done)/1e9, float64(total)/1e9))
				} else {
					setStatus(fmt.Sprintf("Lade %s: %.2f GB", f.Name, float64(done)/1e9))
				}
			}); err != nil {
				setStatus("Download fehlgeschlagen. Ein erneuter Versuch setzt den Download fort.")
				appendLog("FEHLER " + f.Name + ": " + err.Error() + "\r\n")
				return
			}
			st, e := os.Stat(target)
			if e != nil || st.Size() < f.MinSize {
				setStatus("Heruntergeladene Datei ist unvollständig.")
				appendLog("FEHLER: Dateigröße zu klein: " + f.Name + "\r\n")
				return
			}
		}
		setStatus(m.Name + " vollständig installiert. AMD Vulkan wird beim ersten Lauf geprüft.")
		appendLog("Bildmodell vollständig installiert: " + m.Name + "\r\n")
		updateSelectedModelStatus()
	}()
}
func startInstallChat() {
	if !beginBusy() {
		return
	}
	go func() {
		defer endBusy()
		llamaServerPath = locateExecutable(chatEngineDir, "llama-server.exe")
		if llamaServerPath == "" {
			setStatus("Installiere llama.cpp Vulkan-Server …")
			if err := installLlamaEngine(); err != nil {
				setStatus("Chat-Engine-Installation fehlgeschlagen.")
				appendLog("FEHLER llama.cpp: " + err.Error() + "\r\n")
				showMessage("Chat-Engine-Installation fehlgeschlagen", err.Error()+"\r\n\r\nDetails stehen im FluxStudio-Protokoll.")
				return
			}
			llamaServerPath = locateExecutable(chatEngineDir, "llama-server.exe")
		}
		if llamaServerPath == "" {
			err := errors.New("Das heruntergeladene llama.cpp-Archiv enthält keine llama-server.exe. Bitte Installation erneut versuchen und das Protokoll prüfen.")
			setStatus("llama-server.exe wurde nach dem Entpacken nicht gefunden.")
			appendLog("FEHLER llama.cpp: " + err.Error() + "\r\n")
			showMessage("Chatserver fehlt", err.Error())
			return
		}
		target := filepath.Join(modelDir, chatModelFile)
		projector := filepath.Join(modelDir, chatProjectorFile)
		modelOK, projOK := false, false
		if st, e := os.Stat(target); e == nil && st.Size() >= chatModelMin {
			modelOK = true
		}
		if st, e := os.Stat(projector); e == nil && st.Size() >= chatProjectorMin {
			projOK = true
		}
		need := int64(2_400_000_000)
		if !modelOK {
			need += chatModelMin
		}
		if !projOK {
			need += chatProjectorMin
		}
		free := freeDiskBytes(appRoot)
		if free > 0 && free < need {
			msg := fmt.Sprintf("Für Qwen3.5 9B inklusive Bildverständnis werden mindestens %.1f GB freier Speicher benötigt.", float64(need)/1e9)
			setStatus(msg)
			showMessage("Zu wenig Speicherplatz", msg)
			return
		}
		if !modelOK {
			setStatus("Lade Qwen3.5 9B (IQ4_XS, ca. 5,2 GB) …")
			appendLog("Chatmodell: " + chatModelFile + "\r\nQuantisierung IQ4_XS; fortsetzbarer Download.\r\n")
			if err := downloadFile(chatModelURL, target, func(done, total int64) {
				if total > 0 {
					setStatus(fmt.Sprintf("Qwen3.5 9B: %.2f / %.2f GB", float64(done)/1e9, float64(total)/1e9))
				} else {
					setStatus(fmt.Sprintf("Qwen3.5 9B: %.2f GB", float64(done)/1e9))
				}
			}); err != nil {
				msg := "Chatmodell-Download fehlgeschlagen. Ein erneuter Versuch setzt den Download fort.\r\n\r\n" + err.Error()
				setStatus("Chatmodell-Download fehlgeschlagen. Erneut starten setzt fort.")
				appendLog("FEHLER Qwen3.5: " + err.Error() + "\r\n")
				showMessage("Chatmodell-Download fehlgeschlagen", msg)
				return
			}
		}
		if !projOK {
			setStatus("Lade Qwen3.5 Bild-Projektor (ca. 928 MB) …")
			appendLog("Multimodaler Projektor: " + chatProjectorFile + "\r\n")
			if err := downloadFile(chatProjectorURL, projector, func(done, total int64) {
				if total > 0 {
					setStatus(fmt.Sprintf("Bild-Projektor: %.0f / %.0f MB", float64(done)/1e6, float64(total)/1e6))
				}
			}); err != nil {
				msg := "Der Bild-Projektor-Download ist fehlgeschlagen. Ein erneuter Versuch setzt den Download fort.\r\n\r\n" + err.Error()
				setStatus("Bild-Projektor-Download fehlgeschlagen. Erneut starten setzt fort.")
				appendLog("FEHLER Bild-Projektor: " + err.Error() + "\r\n")
				showMessage("Bild-Projektor-Download fehlgeschlagen", msg)
				return
			}
		}
		st, e := os.Stat(target)
		ps, pe := os.Stat(projector)
		if e != nil || st.Size() < chatModelMin || pe != nil || ps.Size() < chatProjectorMin {
			msg := "Chatmodell oder Bild-Projektor ist unvollständig. Bitte Installation erneut starten; vorhandene Teil-Downloads werden fortgesetzt."
			setStatus(msg)
			showMessage("Chatinstallation unvollständig", msg)
			return
		}
		setStatus("Qwen3.5 9B mit Bildverständnis und Vulkan-Chatengine installiert.")
		appendLog("Chatmodell bereit: " + target + "\r\nBild-Projektor bereit: " + projector + "\r\nChat-VRAM-Ziel: ca. 5,0 GiB; 4K Kontext; GPU-Layer werden durch llama.cpp --fit angepasst.\r\n")
		updateSelectedModelStatus()
	}()
}

func installEngine() error {
	return installGitHubZip("https://api.github.com/repos/leejet/stable-diffusion.cpp/releases/latest", engineDir, "win-vulkan-x64.zip", "stable-diffusion.cpp")
}
func installLlamaEngine() error {
	// Known-good Windows x64 Vulkan asset from the current upstream nightly.
	// Use this deterministic URL first: it avoids depending on release-list API
	// pagination, rate limits, or the stable v1.1.1 tag (which has no Windows asset).
	const pinned = "https://github.com/ggml-org/llama.cpp/releases/download/b13044/llama-b13044-bin-win-vulkan-x64.zip"
	appendLog("Chat-Engine: installiere llama.cpp Windows x64 Vulkan (b13044) …\r\n")
	if err := installZipFromURL(pinned, chatEngineDir, "llama.cpp b13044", "llama-b13044-bin-win-vulkan-x64.zip"); err == nil {
		if locateExecutable(chatEngineDir, "llama-server.exe") != "" {
			return nil
		}
		appendLog("Hinweis: b13044-Archiv entpackt, aber llama-server.exe fehlt; versuche Release-Suche.\r\n")
	} else {
		appendLog("Hinweis: direkter llama.cpp-Download fehlgeschlagen: " + err.Error() + "; versuche Release-Suche.\r\n")
	}
	return installGitHubZipFromReleaseList("https://api.github.com/repos/ggml-org/llama.cpp/releases?per_page=100", chatEngineDir, "win-vulkan-x64.zip", "llama.cpp")
}

func installZipFromURL(assetURL, dest, kind, archiveName string) error {
	if err := os.MkdirAll(dest, 0755); err != nil {
		return err
	}
	zipPath := filepath.Join(dest, archiveName)
	if err := downloadFile(assetURL, zipPath, func(done, total int64) {
		if total > 0 {
			setStatus(fmt.Sprintf("Lade %s: %.0f%%", kind, float64(done)*100/float64(total)))
		} else {
			setStatus(fmt.Sprintf("Lade %s: %.2f GB", kind, float64(done)/1e9))
		}
	}); err != nil {
		return err
	}
	if err := extractZip(zipPath, dest); err != nil {
		return err
	}
	_ = os.Remove(zipPath)
	return nil
}

func installGitHubZipFromReleaseList(apiURL, dest, needle, kind string) error {
	client := http.Client{Timeout: 120 * time.Second}
	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "FluxStudio-AI/1.1")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("GitHub API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var releases []githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return err
	}
	assetURL, assetName, releaseTag := "", "", ""
	for _, rel := range releases { // GitHub returns newest releases first.
		for _, a := range rel.Assets {
			n := strings.ToLower(a.Name)
			if strings.Contains(n, strings.ToLower(needle)) && strings.Contains(n, "win-vulkan-x64") {
				assetURL, assetName, releaseTag = a.URL, a.Name, rel.TagName
				break
			}
		}
		if assetURL != "" {
			break
		}
	}
	if assetURL == "" {
		return fmt.Errorf("in %d von GitHub gelieferten Releases wurde kein Windows-x64-Vulkan-Archiv (%s) gefunden; GitHub-API kann limitiert sein", len(releases), needle)
	}
	appendLog(kind + " Nightly/Release " + releaseTag + ": " + assetName + "\r\n")
	zp := filepath.Join(dest, "llama-release-scan-win-vulkan.zip")
	if err := downloadFile(assetURL, zp, func(done, total int64) {
		if total > 0 {
			setStatus(fmt.Sprintf("Lade %s (%s): %.0f%%", kind, releaseTag, float64(done)*100/float64(total)))
		}
	}); err != nil {
		return err
	}
	defer os.Remove(zp)
	if err := extractZip(zp, dest); err != nil {
		return err
	}
	return nil
}
func installGitHubZip(apiURL, dest, needle, kind string) error {
	client := http.Client{Timeout: 120 * time.Second}
	req, _ := http.NewRequest("GET", apiURL, nil)
	req.Header.Set("User-Agent", "FluxStudio-AI/1.0")
	resp, e := client.Do(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("GitHub API HTTP %d: %s", resp.StatusCode, string(b))
	}
	var rel githubRelease
	if e = json.NewDecoder(resp.Body).Decode(&rel); e != nil {
		return e
	}
	assetURL, assetName := "", ""
	for _, a := range rel.Assets {
		n := strings.ToLower(a.Name)
		if strings.Contains(n, needle) {
			assetURL = a.URL
			assetName = a.Name
			break
		}
	}
	if assetURL == "" {
		return fmt.Errorf("kein Windows-x64-Vulkan-Archiv für %s in Release %s gefunden", kind, rel.TagName)
	}
	appendLog(kind + " Release " + rel.TagName + ": " + assetName + "\r\n")
	zp := filepath.Join(dest, "runtime-download.zip")
	if e = downloadFile(assetURL, zp, func(d, t int64) {
		if t > 0 {
			setStatus(fmt.Sprintf("Lade %s: %.0f%%", kind, float64(d)*100/float64(t)))
		}
	}); e != nil {
		return e
	}
	defer os.Remove(zp)
	return extractZip(zp, dest)
}

// Resumable downloader: interrupted Hugging Face model downloads remain in .part files.
func downloadFile(url, dest string, progress func(int64, int64)) error {
	if e := os.MkdirAll(filepath.Dir(dest), 0755); e != nil {
		return e
	}
	tmp := dest + ".part"
	var offset int64
	if st, e := os.Stat(tmp); e == nil {
		offset = st.Size()
	}
	client := http.Client{Timeout: 8 * time.Hour}
	req, e := http.NewRequest("GET", url, nil)
	if e != nil {
		return e
	}
	req.Header.Set("User-Agent", "FluxStudio-AI/1.0 local downloader")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, e := client.Do(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if offset > 0 && resp.StatusCode == http.StatusOK {
		offset = 0
	} else if offset > 0 && resp.StatusCode != http.StatusPartialContent {
		if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
			_ = os.Remove(tmp)
			return errors.New("Download-Resume ungültig; bitte erneut starten")
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("Resume HTTP %d: %s", resp.StatusCode, string(b))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(b))
	}
	flag := os.O_CREATE | os.O_WRONLY
	if offset > 0 {
		flag |= os.O_APPEND
	} else {
		flag |= os.O_TRUNC
	}
	f, e := os.OpenFile(tmp, flag, 0644)
	if e != nil {
		return e
	}
	buf := make([]byte, 2*1024*1024)
	done := offset
	total := int64(-1)
	if resp.ContentLength > 0 {
		total = offset + resp.ContentLength
	}
	last := time.Now()
	for {
		n, re := resp.Body.Read(buf)
		if n > 0 {
			if _, e = f.Write(buf[:n]); e != nil {
				f.Close()
				return e
			}
			done += int64(n)
			if progress != nil && time.Since(last) > 600*time.Millisecond {
				progress(done, total)
				last = time.Now()
			}
		}
		if re == io.EOF {
			break
		}
		if re != nil {
			f.Close()
			return re
		}
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if total > 0 && done != total {
		return fmt.Errorf("Download unvollständig: %d von %d Bytes; Teil bleibt zum Fortsetzen erhalten", done, total)
	}
	_ = os.Remove(dest)
	if e = os.Rename(tmp, dest); e != nil {
		return e
	}
	if progress != nil {
		progress(done, total)
	}
	return nil
}
func extractZip(src, dest string) error {
	r, e := zip.OpenReader(src)
	if e != nil {
		return e
	}
	defer r.Close()
	base, e := filepath.Abs(dest)
	if e != nil {
		return e
	}
	for _, z := range r.File {
		target := filepath.Join(dest, filepath.FromSlash(z.Name))
		abs, _ := filepath.Abs(target)
		rel, er := filepath.Rel(base, abs)
		if er != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return fmt.Errorf("unsicherer ZIP-Pfad: %s", z.Name)
		}
		if z.FileInfo().IsDir() {
			if e = os.MkdirAll(target, 0755); e != nil {
				return e
			}
			continue
		}
		if e = os.MkdirAll(filepath.Dir(target), 0755); e != nil {
			return e
		}
		rc, er := z.Open()
		if er != nil {
			return er
		}
		out, er := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0644)
		if er != nil {
			rc.Close()
			return er
		}
		_, cp := io.Copy(out, rc)
		ce := out.Close()
		rc.Close()
		if cp != nil {
			return cp
		}
		if ce != nil {
			return ce
		}
	}
	return nil
}
func locateExecutable(root, name string) string {
	if root == "" {
		return ""
	}
	found := ""
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return nil
		}
		if !d.IsDir() && strings.EqualFold(d.Name(), name) {
			found = p
			return filepath.SkipAll
		}
		return nil
	})
	return found
}
func parseVulkanGPUName(output string) string {
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "vulkan0") {
			name := strings.TrimSpace(strings.TrimLeft(line[len("Vulkan0"):], "\t :"))
			if name != "" {
				return name
			}
		}
		if i := strings.Index(line, " = "); i >= 0 {
			name := strings.TrimSpace(line[i+3:])
			if j := strings.Index(name, " | "); j >= 0 {
				name = name[:j]
			}
			if strings.Contains(strings.ToLower(name), "radeon") || strings.Contains(strings.ToLower(name), "amd") {
				return name
			}
		}
	}
	if strings.Contains(strings.ToLower(output), "ggml_vulkan") && strings.Contains(strings.ToLower(output), "found") {
		return "Vulkan-Gerät erkannt (Name nicht lesbar)"
	}
	return "Kein Vulkan-Gerät erkannt"
}

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

func updateRuntimeIndicators() {
	proc := kernel32.NewProc("GlobalMemoryStatusEx")
	m := memoryStatusEx{Length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	r, _, _ := proc.Call(uintptr(unsafe.Pointer(&m)))
	if r != 0 {
		used := float64(m.TotalPhys-m.AvailPhys) / (1024 * 1024 * 1024)
		total := float64(m.TotalPhys) / (1024 * 1024 * 1024)
		setText(idRuntimeInfo, fmt.Sprintf("RAM: %.1f / %.1f GiB belegt (%d%%)", used, total, m.MemoryLoad))
	}
	updateSelectedModelStatusLamps()
}

func updateSelectedModelStatusLamps() {
	if controls[idChatLamp] == 0 {
		return
	}
	cs := chatInstallState()
	if cs == "vollständig installiert" {
		setText(idChatLamp, "● Sprachmodell: installiert")
	} else {
		setText(idChatLamp, "● Sprachmodell: "+cs)
	}
	if selectedModel >= 0 && selectedModel < len(imageModels) {
		m := imageModels[selectedModel]
		if modelReady(m) {
			setText(idImageLamp, "● Bildmodell: "+m.Name+" · installiert")
		} else {
			setText(idImageLamp, "● Bildmodell: "+m.Name+" · nicht installiert")
		}
	}
}

func saveDebugLog() {
	var buf [32768]uint16
	name, _ := syscall.UTF16PtrFromString("FluxStudio-Debug.log")
	filterParts := []string{"Logdateien (*.log)", "*.log", "Textdateien (*.txt)", "*.txt", "Alle Dateien (*.*)", "*.*"}
	var filter []uint16
	for _, part := range filterParts {
		filter = append(filter, utf16.Encode([]rune(part))...)
		filter = append(filter, 0)
	}
	filter = append(filter, 0)
	title, _ := syscall.UTF16PtrFromString("Flux Studio Debug-Protokoll speichern")
	of := openFileName{StructSize: uint32(unsafe.Sizeof(openFileName{})), HwndOwner: mainHWND, Filter: &filter[0], FilterIndex: 1, File: &buf[0], MaxFile: uint32(len(buf)), FileTitle: name, Title: title, Flags: ofNPathMustExist | ofNNoChangeDir | ofNExplorer, DefExt: name}
	r, _, _ := procSaveFile.Call(uintptr(unsafe.Pointer(&of)))
	if r == 0 {
		return
	}
	path := syscall.UTF16ToString(buf[:])
	logMu.Lock()
	data, err := os.ReadFile(logFile)
	logMu.Unlock()
	if err != nil {
		showMessage("Debug-Protokoll", "Protokoll konnte nicht gelesen werden: "+err.Error())
		return
	}
	header := []byte("Flux Studio AI Debug-Export\r\nZeit: " + time.Now().Format(time.RFC3339) + "\r\nGPU: " + uiGPUInfo + "\r\nRAM/Modellstatus siehe Protokoll und Oberfläche.\r\n\r\n")
	if err := os.WriteFile(path, append(header, data...), 0644); err != nil {
		showMessage("Debug-Protokoll", "Speichern fehlgeschlagen: "+err.Error())
		return
	}
	setStatus("Debug-Protokoll gespeichert: " + path)
	appendLog("Debug-Protokoll exportiert: " + path + "\r\n")
}

func setGPUInfo(info string) {
	stateMu.Lock()
	uiGPUInfo = info
	stateMu.Unlock()
	if mainHWND != 0 {
		procPost.Call(mainHWND, wmAppUpdate, 0, 0)
	}
}

func detectGPUInfo() {
	cli := locateExecutable(engineDir, "sd-cli.exe")
	if cli == "" {
		setGPUInfo("GPU: Bildengine noch nicht installiert | VRAM-Ziele Bild 5,75 GiB / Chat ca. 5,0 GiB")
		return
	}
	cmd := exec.Command(cli, "--list-devices")
	cmd.Dir = filepath.Dir(cli)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	b, err := cmd.CombinedOutput()
	out := strings.TrimSpace(string(b))
	name := parseVulkanGPUName(out)
	if strings.HasPrefix(name, "Kein ") {
		setGPUInfo("GPU: " + name + " | Zielbudgets Bild 5,75 GiB / Chat ca. 5,0 GiB")
	} else {
		info := "GPU: " + name
		if strings.Contains(strings.ToLower(name), "rx 9060 xt") {
			info += " · 16 GB"
		}
		info += " · AMD Vulkan · Bild 5,75 GiB / Chat ca. 5,0 GiB"
		setGPUInfo(info)
	}
	if out != "" {
		appendLog("Vulkan-Geräteliste:\r\n" + out + "\r\n")
	}
	if err != nil {
		appendLog("Vulkan-Geräteabfrage: " + err.Error() + "\r\n")
	}
}

func checkGPU() {
	if !beginBusy() {
		return
	}
	go func() {
		defer endBusy()
		setStatus("Prüfe Vulkan-Geräte …")
		detectGPUInfo()
		setStatus("GPU-Status oben aktualisiert. Prüfe, ob AMD Radeon RX 9060 XT und AMD Vulkan angezeigt werden.")
	}()
}

func loadSelectedReference() string {
	if referencePathFile == "" {
		return ""
	}
	b, err := os.ReadFile(referencePathFile)
	if err != nil {
		return ""
	}
	path := strings.TrimSpace(string(b))
	if path == "" {
		return ""
	}
	if _, err := os.Stat(path); err != nil {
		appendLog("Gespeicherte Eingabereferenz ist nicht mehr erreichbar; sie wird zurückgesetzt: " + path + "\r\n")
		_ = os.Remove(referencePathFile)
		return ""
	}
	return path
}

func saveSelectedReference(path string) {
	if referencePathFile == "" {
		return
	}
	if strings.TrimSpace(path) == "" {
		if err := os.Remove(referencePathFile); err != nil && !os.IsNotExist(err) {
			appendLog("Eingabereferenz konnte nicht aus der Sitzungseinstellung entfernt werden: " + err.Error() + "\r\n")
		}
		return
	}
	if err := os.WriteFile(referencePathFile, []byte(path), 0600); err != nil {
		appendLog("Eingabereferenz konnte nicht für den nächsten Start gespeichert werden: " + err.Error() + "\r\n")
	}
}

func pickImage() {
	// OPENFILENAME.lpstrFilter is a MULTI_SZ (double-NUL terminated), not a
	// normal UTF-16 string. UTF16PtrFromString rejects embedded NULs and was
	// silently returning a nil filter in the previous build.
	filterWords := []string{"Bilddateien (*.png;*.jpg;*.jpeg;*.gif)", "*.png;*.jpg;*.jpeg;*.gif", "Alle Dateien (*.*)", "*.*"}
	var filterBuf []uint16
	for _, part := range filterWords {
		filterBuf = append(filterBuf, utf16.Encode([]rune(part))...)
		filterBuf = append(filterBuf, 0)
	}
	filterBuf = append(filterBuf, 0)
	buf := make([]uint16, 32768)
	title, _ := syscall.UTF16PtrFromString("Bild zum Bearbeiten auswählen")
	of := openFileName{StructSize: uint32(unsafe.Sizeof(openFileName{})), HwndOwner: mainHWND, Filter: &filterBuf[0], FilterIndex: 1, File: &buf[0], MaxFile: uint32(len(buf)), Title: title, Flags: ofNFileMustExist | ofNPathMustExist | ofNNoChangeDir | ofNExplorer}
	r, _, _ := procOpenFile.Call(uintptr(unsafe.Pointer(&of)))
	if r != 0 {
		selectedImage = syscall.UTF16ToString(buf)
		if _, err := os.Stat(selectedImage); err != nil {
			appendLog("FEHLER Eingabebild-Datei nicht lesbar: " + selectedImage + " — " + err.Error() + "\r\n")
			setStatus("Die ausgewählte Bilddatei ist nicht erreichbar.")
			return
		}
		saveSelectedReference(selectedImage)
		setText(idImagePath, selectedImage)
		setPreview(idSourcePreview, selectedImage)
		setStatus("Eingabebild geladen: " + filepath.Base(selectedImage))
		appendLog("Eingabebild geladen: " + selectedImage + "\r\n")
	}
}
func refreshPreviews() {
	// Keep the two panes independent. The left pane always shows the selected
	// reference image; the right pane always shows the latest generated result.
	if selectedImage != "" {
		setPreview(idSourcePreview, selectedImage)
	} else {
		setPreview(idSourcePreview, "")
	}
	if lastOutput != "" {
		setPreview(idOutputPreview, lastOutput)
	} else {
		setPreview(idOutputPreview, "")
	}
}

// postPreview marshals bitmap creation and STATIC-control updates onto the UI
// thread. This prevents races between the generator goroutine and WM_SIZE timer.
func postPreview(id int, path string) {
	pendingPreviewMu.Lock()
	pendingPreviews[id] = path
	pendingPreviewMu.Unlock()
	if mainHWND != 0 {
		procPost.Call(mainHWND, wmAppPreview, uintptr(id), 0)
	}
}
func schedulePreviewRefresh() {
	if mainHWND == 0 {
		return
	}
	// WM_SIZE may arrive several times while Windows recalculates child sizes.
	// Refresh only after the layout has settled to avoid transient 0x0 previews.
	procKillTimer.Call(mainHWND, previewRefreshTimer)
	procSetTimer.Call(mainHWND, previewRefreshTimer, 180, 0)
}

var errPreviewNotReady = errors.New("Vorschaufenster hat noch keine stabile Größe")

func clearPreviewBitmap(id int, h uintptr) {
	procSend.Call(h, stmSetImage, imageBitmap, 0)
	if old := bitmapHandles[id]; old != 0 {
		procDeleteObject.Call(old)
		delete(bitmapHandles, id)
	}
}

func setPreview(id int, path string) {
	h := controls[id]
	if h == 0 {
		return
	}
	if path == "" {
		clearPreviewBitmap(id, h)
		placeholder := "Noch kein Bild"
		if id == idSourcePreview {
			placeholder = "Noch kein Eingabebild"
		} else if id == idOutputPreview {
			placeholder = "Noch kein Bild erzeugt"
		}
		p, _ := syscall.UTF16PtrFromString(placeholder)
		procSetText.Call(h, uintptr(unsafe.Pointer(p)))
		procInvalidateRect.Call(h, 0, 1)
		procUpdate.Call(h)
		return
	}

	// Render first, then swap. Keep the current bitmap visible until a valid
	// replacement exists so a transient 0x0 resize can never blank the pane.
	bmp, err := renderBitmap(path, id)
	if err != nil || bmp == 0 {
		if errors.Is(err, errPreviewNotReady) {
			schedulePreviewRefresh()
			return
		}
		clearPreviewBitmap(id, h)
		msg := "Bildvorschau konnte nicht geladen werden: " + filepath.Base(path)
		if err != nil {
			msg += " (" + err.Error() + ")"
		}
		setText(idImagePath, msg)
		appendLog("FEHLER Vorschau: " + path + " — " + msg + "\r\n")
		p, _ := syscall.UTF16PtrFromString("Vorschau nicht lesbar – siehe Protokoll")
		procSetText.Call(h, uintptr(unsafe.Pointer(p)))
		procInvalidateRect.Call(h, 0, 1)
		procUpdate.Call(h)
		return
	}

	old := bitmapHandles[id]
	procSend.Call(h, stmSetImage, imageBitmap, bmp)
	bitmapHandles[id] = bmp
	if old != 0 && old != bmp {
		procDeleteObject.Call(old)
	}
	procInvalidateRect.Call(h, 0, 1)
	procUpdate.Call(h)
}

func renderBitmap(path string, id int) (uintptr, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, fmt.Errorf("Datei kann nicht geöffnet werden: %w", err)
	}
	defer file.Close()
	source, format, err := image.Decode(file)
	if err != nil {
		return 0, fmt.Errorf("Bilddecoder: %w", err)
	}
	if format != "png" && format != "jpeg" && format != "gif" {
		return 0, fmt.Errorf("Bildformat %q wird für die Vorschau nicht unterstützt", format)
	}
	bounds := source.Bounds()
	sw, sh := bounds.Dx(), bounds.Dy()
	if sw <= 0 || sh <= 0 {
		return 0, errors.New("Bild hat ungültige Abmessungen")
	}
	rct := rect{}
	if r, _, _ := procGetClientRect.Call(controls[id], uintptr(unsafe.Pointer(&rct))); r == 0 {
		return 0, fmt.Errorf("%w: GetClientRect fehlgeschlagen (Win32 %d)", errPreviewNotReady, win32LastError())
	}
	w, h := int(rct.Right-rct.Left), int(rct.Bottom-rct.Top)
	if w < 40 || h < 40 {
		return 0, fmt.Errorf("%w (%dx%d)", errPreviewNotReady, w, h)
	}
	// Use a top-down 32-bit DIB rendered from Go image decoders. This avoids GDI+
	// codec availability and Unicode path issues, and works for PNG/JPEG/GIF.
	info := bitmapInfo{Header: bitmapInfoHeader{
		Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: int32(w), Height: -int32(h),
		Planes: 1, BitCount: 32, Compression: 0, SizeImage: uint32(w * h * 4),
	}}
	hdc, _, _ := procGetDC.Call(mainHWND)
	if hdc == 0 {
		return 0, fmt.Errorf("GetDC fehlgeschlagen (Win32 %d)", win32LastError())
	}
	defer procReleaseDC.Call(mainHWND, hdc)
	pixels := make([]byte, w*h*4)
	// Letterbox background (#20242b).
	for i := 0; i < len(pixels); i += 4 {
		pixels[i+0], pixels[i+1], pixels[i+2], pixels[i+3] = 0x2b, 0x24, 0x20, 0
	}
	scale := math.Min(float64(w)/float64(sw), float64(h)/float64(sh))
	dw := int(float64(sw) * scale)
	dh := int(float64(sh) * scale)
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	dx, dy := (w-dw)/2, (h-dh)/2
	for y := 0; y < dh; y++ {
		sy := bounds.Min.Y + minInt(sh-1, int((float64(y)+0.5)*float64(sh)/float64(dh)))
		for x := 0; x < dw; x++ {
			sx := bounds.Min.X + minInt(sw-1, int((float64(x)+0.5)*float64(sw)/float64(dw)))
			r, g, b, a := source.At(sx, sy).RGBA() // RGB values are premultiplied by alpha.
			invA := uint32(0xffff) - a
			// Composite transparency against the dark preview background.
			r = r + uint32(0x20*257)*invA/0xffff
			g = g + uint32(0x24*257)*invA/0xffff
			b = b + uint32(0x2b*257)*invA/0xffff
			o := ((dy+y)*w + dx + x) * 4
			pixels[o+0] = byte(b >> 8)
			pixels[o+1] = byte(g >> 8)
			pixels[o+2] = byte(r >> 8)
			pixels[o+3] = 0
		}
	}
	// CreateDIBSection supplies directly addressable bitmap memory. Unlike the
	// old CreateCompatibleBitmap + SetDIBits path, this avoids the intermittent
	// zero-scanline copies observed on the user's Windows system.
	var dibBits uintptr
	hbitmap, _, _ := procCreateDIBSection.Call(
		hdc,
		uintptr(unsafe.Pointer(&info)),
		0, // DIB_RGB_COLORS
		uintptr(unsafe.Pointer(&dibBits)),
		0,
		0,
	)
	if hbitmap == 0 || dibBits == 0 {
		if hbitmap != 0 {
			procDeleteObject.Call(hbitmap)
		}
		return 0, fmt.Errorf("CreateDIBSection fehlgeschlagen (Win32 %d)", win32LastError())
	}
	procRtlMoveMemory.Call(dibBits, uintptr(unsafe.Pointer(&pixels[0])), uintptr(len(pixels)))
	runtime.KeepAlive(pixels)
	return hbitmap, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func sendChat() {
	user := strings.TrimSpace(textOf(idChatInput))
	if user == "" {
		return
	}
	if !beginBusy() {
		return
	}
	setText(idChatInput, "")
	appendChat("user", user)
	chatMessages = append(chatMessages, apiMessage{Role: "user", Content: user})
	if len(chatMessages) > 24 {
		chatMessages = append([]apiMessage(nil), chatMessages[len(chatMessages)-24:]...)
	}
	requestMessages := append([]apiMessage(nil), chatMessages...)
	hasReference := strings.TrimSpace(selectedImage) != ""
	go func() {
		autoGenerate := false
		defer func() {
			endBusy()
			if autoGenerate && mainHWND != 0 {
				// Post only after endBusy so startGenerate can acquire the busy state.
				procPost.Call(mainHWND, wmAppAutoGenerate, 0, 0)
			}
		}()
		setStatus("Starte lokalen Qwen3.5 9B-Assistenten …")
		if e := ensureChatServer(); e != nil {
			setStatus("Chatmodell konnte nicht gestartet werden.")
			appendLog("FEHLER Chatserver: " + e.Error() + "\r\n")
			appendChat("assistant", "Ich konnte das lokale Chatmodell nicht starten. Prüfe, ob Chatmodell und llama.cpp installiert sind.")
			return
		}
		setStatus("Qwen3.5 9B verarbeitet deine Nachricht …")
		reply, e := requestChat(requestMessages)
		if e != nil {
			setStatus("Chat-Anfrage fehlgeschlagen.")
			appendLog("FEHLER Chat-API: " + e.Error() + "\r\n")
			appendChat("assistant", "Die lokale Chat-Anfrage ist fehlgeschlagen: "+e.Error())
			return
		}
		chatMessages = append(chatMessages, apiMessage{Role: "assistant", Content: reply})
		plain, prompt := extractImagePrompt(reply)

		// Some local model responses explain the requested edit but omit the
		// machine-readable action block. In that case, explicitly compile the
		// conversation into an image prompt instead of leaving the user with
		// text-only advice.
		if prompt == "" && isImageActionRequest(user, hasReference) {
			setStatus("Änderungswunsch erkannt. Der Assistent erstellt den ausführbaren Bildauftrag …")
			appendLog("Bildänderung erkannt, obwohl der Chat keinen [BILDAUFTRAG]-Block geliefert hat; starte Prompt-Compiler-Fallback.\r\n")
			compileMessages := append([]apiMessage(nil), requestMessages...)
			compileMessages = append(compileMessages, apiMessage{Role: "assistant", Content: reply})
			compileMessages = append(compileMessages, apiMessage{Role: "user", Content: "Setze meinen letzten Bildwunsch jetzt um. Erstelle daraus den ausführbaren Bildauftrag. Gib keine Erklärung, sondern ausschließlich den geforderten [BILDAUFTRAG]-Block aus."})
			compiled, compileErr := requestChatWithSystem(compileMessages, imagePromptSystem)
			if compileErr == nil {
				_, prompt = extractImagePrompt(compiled)
				if prompt == "" {
					prompt = strings.TrimSpace(compiled)
				}
				appendLog("Prompt-Compiler-Fallback erfolgreich abgeschlossen.\r\n")
			} else {
				appendLog("FEHLER Prompt-Compiler-Fallback: " + compileErr.Error() + "\r\n")
			}
			// Last-resort path: the user's explicit visual direction is still
			// actionable. Keep the current image intact and apply only that edit.
			if strings.TrimSpace(prompt) == "" {
				prompt = fallbackImagePrompt(user, hasReference)
				appendLog("Hinweis: Verwende direkten Bildprompt-Fallback aus dem Nutzerwunsch.\r\n")
			}
		}

		if strings.TrimSpace(prompt) != "" {
			currentPrompt = strings.TrimSpace(prompt)
			display := strings.TrimSpace(plain)
			if display != "" {
				display += "\r\n\r\n"
			}
			if display == "" {
				display = "Verstanden. Ich setze die gewünschte Bildänderung jetzt um.\r\n\r\n"
			}
			display += "Bildauftrag übernommen. Die Änderung wird jetzt am aktuellen Bild ausgeführt."
			appendChat("assistant", display)
			setStatus("Bildauftrag erkannt. Die Bildgenerierung startet automatisch …")
			appendLog("Bildauftrag durch Chat-Assistent vorbereitet; automatische Bildgenerierung wird gestartet.\r\n")
			autoGenerate = true
		} else {
			appendChat("assistant", plain)
			setStatus("Antwort vom lokalen Chatmodell erhalten.")
		}
	}()
}

// isImageActionRequest separates normal conversation from actual generation
// and editing requests. Visual edits on a loaded image are actionable even
// when phrased as a description (e.g. "Die Farbpalette sollte düster wirken").
func isImageActionRequest(user string, hasReference bool) bool {
	s := strings.ToLower(strings.TrimSpace(user))
	if s == "" {
		return false
	}
	for _, q := range []string{"wo ist das bild", "wo finde ich das bild", "warum sehe ich das bild nicht", "wie funktioniert", "was bedeutet http", "was ist http", "warum funktioniert"} {
		if strings.HasPrefix(s, q) {
			return false
		}
	}
	explicit := []string{
		"bearbeite", "bearbeiten", "ändere", "aendere", "verändere", "veraendere", "überarbeite", "ueberarbeite",
		"verbessere", "korrigiere", "mach ", "mache ", "füge", "fuege", "entferne", "ersetze", "ändere", "sollte", "sollen", "soll ",
		"dunkler", "heller", "weniger ", "make ", "edit ", "change ", "add ", "remove ", "replace ", "improve ",
		"should be", "make it", "please make", "color palette", "colour palette", "farbpalette", "farbton", "farbtöne", "farbtoene",
	}
	for _, token := range explicit {
		if strings.Contains(s, token) {
			return true
		}
	}
	if hasReference && len([]rune(s)) >= 35 {
		visual := []string{"farbe", "palette", "licht", "hintergrund", "wald", "motiv", "stil", "kontrast", "textur", "fell", "blut", "schatten", "nebel", "komposition", "atmosphäre", "atmosphaere", "grün", "gruen", "rot", "braun", "düster", "duester", "entsättigt", "entsaettigt"}
		for _, token := range visual {
			if strings.Contains(s, token) {
				return true
			}
		}
	}
	// A detailed visual description without a reference image is usually a
	// text-to-image request in this image-centric application.
	if !hasReference && len([]rune(s)) >= 70 {
		visual := 0
		for _, token := range []string{"wildschwein", "wald", "comic", "illustration", "hintergrund", "licht", "farben", "farbpalette", "portrait", "szene", "kamera", "fotorealistisch", "düster", "duester"} {
			if strings.Contains(s, token) {
				visual++
			}
		}
		return visual >= 2
	}
	return false
}

func fallbackImagePrompt(user string, hasReference bool) string {
	if hasReference {
		return "Edit the provided reference image. Preserve the existing subject, identity, pose, framing, camera angle and overall composition. Apply the user's requested visual changes exactly and avoid introducing unrelated objects or changing the scene layout. Requested changes: " + strings.TrimSpace(user)
	}
	return "Create an image following this visual description. Respect the requested subject, composition, palette, lighting and style. Do not add unrelated elements. Description: " + strings.TrimSpace(user)
}

func ensureChatServer() error {
	chatMu.Lock()
	if chatReady && chatCmd != nil {
		chatMu.Unlock()
		return nil
	}
	chatMu.Unlock()
	server := locateExecutable(chatEngineDir, "llama-server.exe")
	if server == "" {
		return errors.New("llama-server.exe fehlt; zuerst Chatmodell installieren")
	}
	model := filepath.Join(modelDir, chatModelFile)
	st, e := os.Stat(model)
	if e != nil || st.Size() < chatModelMin {
		return errors.New("Qwen3.5-9B-GGUF fehlt oder ist unvollständig")
	}
	port, e := freePort()
	if e != nil {
		return e
	}
	projector := filepath.Join(modelDir, chatProjectorFile)
	if st, e := os.Stat(projector); e != nil || st.Size() < chatProjectorMin {
		return errors.New("Qwen3.5-9B-Bildprojektor fehlt oder ist unvollständig; installiere das Chatmodell erneut")
	}
	args := []string{"--model", model, "--mmproj", projector, "--no-mmproj-offload", "--host", "127.0.0.1", "--port", strconv.Itoa(port), "--ctx-size", "4096", "--flash-attn", "on", "--cache-type-k", "q8_0", "--cache-type-v", "q8_0", "--fit", "on", "--fit-target", chatVRAMFreeTarget, "--fit-ctx", "4096", "--batch-size", "128", "--ubatch-size", "64", "--jinja", "--parallel", "1"}
	cmd := exec.Command(server, args...)
	cmd.Dir = filepath.Dir(server)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	stdout, er := cmd.StdoutPipe()
	if er != nil {
		return er
	}
	stderr, er := cmd.StderrPipe()
	if er != nil {
		return er
	}
	if er = cmd.Start(); er != nil {
		return er
	}
	done := make(chan struct{})
	chatMu.Lock()
	chatCmd = cmd
	chatDone = done
	chatPort = port
	chatReady = false
	chatMu.Unlock()
	go streamProcessLog(stdout, "")
	go streamProcessLog(stderr, "[llama.cpp] ")
	go func() {
		we := cmd.Wait()
		chatMu.Lock()
		if chatCmd == cmd {
			chatReady = false
		}
		chatMu.Unlock()
		if we != nil {
			appendLog("Chatserver beendet: " + we.Error() + "\r\n")
		}
		close(done)
	}()
	client := http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(180 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-done:
			return errors.New("llama-server.exe wurde beim Start beendet; Details im Protokoll")
		default:
		}
		resp, er := client.Get(fmt.Sprintf("http://127.0.0.1:%d/health", port))
		if er == nil {
			resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				chatMu.Lock()
				chatReady = true
				chatMu.Unlock()
				appendLog("Lokaler Chatserver bereit auf 127.0.0.1:" + strconv.Itoa(port) + "\r\n")
				return nil
			}
		}
		time.Sleep(900 * time.Millisecond)
	}
	stopChatServer()
	return errors.New("Zeitüberschreitung beim Start von Qwen3.5 9B; prüfe Vulkan-Treiber und VRAM")
}
func streamProcessLog(r io.Reader, prefix string) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 4096), 2*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line != "" {
			appendLog(prefix + line + "\r\n")
		}
	}
	if e := sc.Err(); e != nil {
		appendLog("Protokollfehler: " + e.Error() + "\r\n")
	}
}
func requestChat(messages []apiMessage) (string, error) {
	return requestChatWithSystem(messages, chatSystemPrompt)
}

func requestChatWithSystem(messages []apiMessage, systemPrompt string) (string, error) {
	chatMu.Lock()
	port := chatPort
	ready := chatReady
	chatMu.Unlock()
	if !ready {
		return "", errors.New("Chatserver ist nicht bereit")
	}
	state := "App-Kontext: "
	if selectedImage != "" {
		state += "Ein Referenzbild ist ausgewählt (" + filepath.Base(selectedImage) + "). Es wird bei der Bildbearbeitung an die Bildengine übergeben. "
	} else {
		state += "Kein Referenzbild ausgewählt. "
	}
	if lastOutput != "" {
		state += "Ein vorheriges Ergebnis existiert (" + filepath.Base(lastOutput) + "). "
	}
	state += "Wenn ein Referenzbild angehängt ist, kannst du dessen sichtbare Inhalte analysieren. Unterscheide klar zwischen tatsächlich sichtbaren Details und Vermutungen."

	// Qwen3.5's llama.cpp Jinja template accepts one leading system message.
	// The previous build sent two system entries, triggering HTTP 500.
	m := make([]apiMessage, 0, len(messages)+1)
	m = append(m, apiMessage{Role: "system", Content: systemPrompt + "\n\n" + state})
	for _, msg := range messages {
		role := strings.ToLower(strings.TrimSpace(msg.Role))
		if role != "user" && role != "assistant" {
			continue
		}
		m = append(m, apiMessage{Role: role, Content: msg.Content})
	}
	// Qwen3.5 receives the currently selected image as multimodal context on the latest user turn.
	if selectedImage != "" && len(m) > 0 && m[len(m)-1].Role == "user" {
		if dataURL, err := imageDataURL(selectedImage); err == nil {
			last := m[len(m)-1]
			textContent, _ := last.Content.(string)
			last.Content = []chatContentPart{
				{Type: "text", Text: textContent + "\n\nHier ist das aktuell ausgewählte Referenzbild. Berücksichtige es bei deiner Antwort und beschreibe relevante sichtbare Details."},
				{Type: "image_url", ImageURL: &chatImageURL{URL: dataURL}},
			}
			m[len(m)-1] = last
		} else {
			appendLog("Hinweis: Referenzbild konnte nicht an den Chat übertragen werden: " + err.Error() + "\r\n")
		}
	}
	reqBody := chatRequest{Model: "local-qwen", Messages: m, Temperature: 0.45, MaxTokens: 1400, Stream: false}
	b, _ := json.Marshal(reqBody)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "POST", fmt.Sprintf("http://127.0.0.1:%d/v1/chat/completions", port), bytes.NewReader(b))
	if e != nil {
		return "", e
	}
	req.Header.Set("Content-Type", "application/json")
	resp, e := (&http.Client{Timeout: 12 * time.Minute}).Do(req)
	if e != nil {
		return "", e
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(data))
	}
	var out chatResponse
	if e = json.NewDecoder(resp.Body).Decode(&out); e != nil {
		return "", e
	}
	if len(out.Choices) == 0 {
		return "", errors.New("Chatserver lieferte keine Antwort")
	}
	reply, ok := out.Choices[0].Message.Content.(string)
	if !ok {
		return "", errors.New("Chatserver lieferte eine Antwort im unerwarteten Format")
	}
	return reply, nil
}
func imageDataURL(path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if st.Size() <= 0 || st.Size() > chatImageMaxBytes {
		return "", fmt.Errorf("Bildgröße %.1f MB liegt außerhalb des Chatlimits von 20 MB", float64(st.Size())/1e6)
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".png" && ext != ".jpg" && ext != ".jpeg" && ext != ".webp" && ext != ".gif" {
		return "", fmt.Errorf("Bildformat %s wird für die visuelle Chatübergabe nicht unterstützt", ext)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	mediaType := mime.TypeByExtension(ext)
	if mediaType == "" {
		mediaType = "image/jpeg"
	}
	return "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

func extractImagePrompt(s string) (string, string) {
	upper := strings.ToUpper(s)
	const openTag = "[BILDAUFTRAG]"
	const closeTag = "[/BILDAUFTRAG]"
	start := strings.Index(upper, openTag)
	if start < 0 {
		return strings.TrimSpace(s), ""
	}
	contentStart := start + len(openTag)
	endRel := strings.Index(upper[contentStart:], closeTag)
	contentEnd := len(s)
	plainEnd := len(s)
	if endRel >= 0 {
		contentEnd = contentStart + endRel
		plainEnd = contentEnd + len(closeTag)
	}
	p := strings.TrimSpace(s[contentStart:contentEnd])
	// Remove accidental Markdown fences around a model-generated prompt.
	p = strings.TrimSpace(strings.TrimPrefix(strings.TrimSuffix(p, "```"), "```"))
	plain := strings.TrimSpace(s[:start] + "\r\n" + s[plainEnd:])
	if p == "" {
		return strings.TrimSpace(s), ""
	}
	return plain, p
}
func stopChatServer() {
	chatMu.Lock()
	cmd := chatCmd
	done := chatDone
	chatReady = false
	chatCmd = nil
	chatMu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		if done != nil {
			select {
			case <-done:
			case <-time.After(8 * time.Second):
			}
		}
	}
}
func freePort() (int, error) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		return 0, e
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func startGenerate() {
	prompt := strings.TrimSpace(currentPrompt)
	if prompt == "" {
		showMessage("Bildauftrag fehlt", "Beschreibe zuerst im Chat, welches Bild du erzeugen oder bearbeiten möchtest. Der FLUX-Assistent bereitet daraus den Bildauftrag vor.")
		return
	}
	if !beginBusy() {
		return
	}
	idx := selectedModel
	if idx < 0 || idx >= len(imageModels) {
		idx = 0
	}
	m := imageModels[idx]
	if locateExecutable(engineDir, "sd-cli.exe") == "" {
		endBusy()
		showMessage("Bildengine fehlt", "Bitte zuerst die Vulkan-Bildengine installieren.")
		return
	}
	if !modelReady(m) {
		endBusy()
		showMessage("Bildmodell fehlt", m.Name+" ist noch nicht vollständig installiert. Klicke auf „Ausgewähltes Bildmodell laden“.")
		return
	}
	res := selectedCombo(idResolution)
	sizes := [][2]int{{768, 768}, {1024, 1024}, {1024, 768}, {768, 1024}, {1280, 832}, {832, 1280}}
	if res < 0 || res >= len(sizes) {
		res = 1
	}
	w, h := sizes[res][0], sizes[res][1]
	img := selectedImage
	go func() {
		defer endBusy()
		setStatus("Beende den Chatserver und reserviere VRAM für die Bildgenerierung …")
		stopChatServer()
		cli := locateExecutable(engineDir, "sd-cli.exe")
		outDir := outputDir()
		_ = os.MkdirAll(outDir, 0755)
		out := filepath.Join(outDir, "FluxStudio_"+time.Now().Format("20060102_150405")+".png")
		args := []string{"--diffusion-model", filepath.Join(modelDir, m.Diffusion), "--vae", filepath.Join(modelDir, m.VAE), "--llm", filepath.Join(modelDir, m.LLM), "-p", prompt, "--cfg-scale", m.CFG, "--steps", strconv.Itoa(m.Steps), "--sampling-method", "euler", "--backend", "vulkan0", "--auto-fit", "on", "--max-vram", "vulkan0=" + imageVRAMTarget, "-W", strconv.Itoa(w), "-H", strconv.Itoa(h), "-v", "-o", out}
		if m.Sigmas != "" {
			args = append(args, "--sigmas", m.Sigmas)
		}
		if strings.HasPrefix(m.Name, "FLUX.2 Klein") {
			args = append(args, "--flash-attn", "auto")
		}
		if strings.HasPrefix(m.Name, "Qwen-Image 2.1") {
			args = append(args, "--vae-tiling")
		}
		if img != "" {
			args = append(args, "-r", img)
			if m.NeedsVision {
				args = append(args, "--llm_vision", filepath.Join(modelDir, m.Vision))
			}
		}
		mode := "Bildgenerierung"
		if img != "" {
			mode = "Bildbearbeitung"
		}
		setStatus(mode + " mit " + m.Name + " über AMD Vulkan läuft …")
		appendLog("\r\n" + mode + " / " + m.Name + "\r\nAuflösung: " + strconv.Itoa(w) + " × " + strconv.Itoa(h) + "\r\nVRAM-Budget: " + imageVRAMTarget + " GiB (vulkan0); Auto-fit aktiv.\r\nPrompt: " + prompt + "\r\n")
		cmd := exec.Command(cli, args...)
		cmd.Dir = filepath.Dir(cli)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		stdout, e := cmd.StdoutPipe()
		if e != nil {
			setStatus("Engine-Ausgabe konnte nicht geöffnet werden.")
			appendLog("FEHLER: " + e.Error() + "\r\n")
			return
		}
		stderr, e := cmd.StderrPipe()
		if e != nil {
			setStatus("Engine-Fehlerausgabe konnte nicht geöffnet werden.")
			return
		}
		if e = cmd.Start(); e != nil {
			setStatus("Bildengine konnte nicht gestartet werden.")
			appendLog("FEHLER Start sd-cli.exe: " + e.Error() + "\r\n")
			return
		}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); streamProcessLog(stdout, "") }()
		go func() { defer wg.Done(); streamProcessLog(stderr, "[sd-cli] ") }()
		wg.Wait()
		if e = cmd.Wait(); e != nil {
			setStatus("Bildgenerierung fehlgeschlagen. Prüfe das Protokoll.")
			appendLog("FEHLER sd-cli: " + e.Error() + "\r\n")
			return
		}
		st, e := os.Stat(out)
		if e != nil || st.Size() < 1000 {
			setStatus("Es wurde keine gültige Bilddatei erzeugt.")
			return
		}
		lastOutput = out
		// Das Original-Eingabebild bleibt als feste Referenz unverändert. Nur die rechte
		// Vorschau und lastOutput werden auf das neue Ergebnis aktualisiert.
		postPreview(idOutputPreview, out)
		if img != "" {
			setStatus("Fertig. Das Ergebnis wurde gespeichert. Das ursprüngliche Eingabebild bleibt unverändert als Referenz ausgewählt.")
		} else {
			setStatus("Fertig. Das Ergebnis wurde gespeichert. Es wurde kein Eingabebild als Referenz verwendet.")
		}
		appendLog("Bild erfolgreich gespeichert. Die Eingabereferenz wurde nicht verändert. Chatmodell wird beim nächsten Chat auf Wunsch neu geladen.\r\n")
	}()
}

func outputDir() string {
	home := os.Getenv("USERPROFILE")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, "Pictures", "FluxStudio")
}
func openFolder() { p := outputDir(); _ = os.MkdirAll(p, 0755); openPath(p) }
func openLastImage() {
	if lastOutput == "" {
		showMessage("Flux Studio", "In dieser Sitzung wurde noch kein Bild erzeugt.")
		return
	}
	openPath(lastOutput)
}
func openPath(path string) {
	verb, _ := syscall.UTF16PtrFromString("open")
	p, _ := syscall.UTF16PtrFromString(path)
	procShellExecute.Call(mainHWND, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(p)), 0, 0, 1)
}
func findLatestImage(dir string) string {
	ents, e := os.ReadDir(dir)
	if e != nil {
		return ""
	}
	var newest time.Time
	found := ""
	for _, it := range ents {
		if it.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(it.Name()))
		if ext != ".png" && ext != ".jpg" && ext != ".jpeg" && ext != ".gif" {
			continue
		}
		p := filepath.Join(dir, it.Name())
		st, e := it.Info()
		if e == nil && st.ModTime().After(newest) {
			newest = st.ModTime()
			found = p
		}
	}
	return found
}
func freeDiskBytes(path string) int64 {
	_ = os.MkdirAll(path, 0755)
	p, _ := syscall.UTF16PtrFromString(path)
	var avail, total, totalFree uint64
	r, _, _ := procDiskSpace.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&avail)), uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&totalFree)))
	if r == 0 {
		return -1
	}
	return int64(avail)
}
func verifySHA256(path, expected string) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return e
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, expected) {
		return fmt.Errorf("SHA-256 mismatch: %s", got)
	}
	return nil
}

var _ = verifySHA256
