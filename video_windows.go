//go:build windows

package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

const (
	idTabStudio           = 1100
	idTabVideo            = 1101
	idVideoModelSelect    = 1110
	idVideoEngine         = 1111
	idVideoModelInstall   = 1112
	idVideoPrompt         = 1113
	idVideoResolution     = 1114
	idVideoDuration       = 1115
	idVideoPickImage      = 1116
	idVideoClearImage     = 1117
	idVideoImagePath      = 1118
	idVideoGenerate       = 1119
	idVideoPreview        = 1120
	idVideoOpen           = 1121
	idVideoStatus         = 1122
	idVideoAspect         = 1123
	idVideoImagePreview   = 1124
	idVideoModelUninstall = 1125
	wmAppVideoUpdate      = 0x8005
	wmAppVideoReady       = 0x8006
	ssBlackRect           = 0x0007
	videoMenuBase         = 1400
)

type videoModelInfo struct {
	ModelType          string   `json:"model_type"`
	Name               string   `json:"name"`
	Description        string   `json:"description"`
	Available          bool     `json:"available"`
	Availability       string   `json:"availability_status"`
	TextToVideo        bool     `json:"text_to_video"`
	ImageToVideo       bool     `json:"image_to_video"`
	AudioOutput        bool     `json:"audio_output"`
	Inputs             []string `json:"inputs"`
	Outputs            []string `json:"outputs"`
	AllowedResolutions []string `json:"allowed_resolutions"`
	LockResolutions    bool     `json:"lock_resolutions"`
}

var (
	videoEngineDir         string
	videoRootDir           string
	videoModelDir          string
	videoCLIPath           string
	videoOutputDir         string
	videoReferencePath     string
	lastVideoOutput        string
	videoReferenceImage    string
	videoModels            []videoModelInfo
	selectedVideoModel     string
	selectedVideoModelName string
	activeVideoTab         bool
	videoUIStatus          string
	videoPendingOutput     string
	videoStateMu           sync.Mutex
	videoModelsLoaded      bool
	videoResolutionOptions []resolutionOption
	videoSectionLabel      uintptr
	videoPromptLabel       uintptr
	videoAspectLabel       uintptr
	videoResolutionLabel   uintptr
	videoDurationLabel     uintptr
	videoPreviewLabel      uintptr
	videoImagePreviewLabel uintptr
	mfPlayer               uintptr
	mfStarted              bool
	mfCallbackOnce         sync.Once
	mfCallbackObject       mfPlayerCallback
	mfCallbackVTable       [4]uintptr
	mfCallbackRefs         int32
)

type mfPlayerCallback struct {
	VTable *[4]uintptr
}

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	iidIUnknown = guid{Data1: 0x00000000, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	// IID_IMFPMediaPlayerCallback from mfplay.h.
	iidMFPlayerCallback = guid{Data1: 0x766C8FFB, Data2: 0x5FDB, Data3: 0x4FEA, Data4: [8]byte{0xA2, 0x8D, 0xB9, 0x12, 0x99, 0x6F, 0x51, 0xBD}}
	mfplayDLL           = syscall.NewLazyDLL("mfplay.dll")
	mfplatDLL           = syscall.NewLazyDLL("mfplat.dll")
	ole32DLL            = syscall.NewLazyDLL("ole32.dll")
	procMFPCreate       = mfplayDLL.NewProc("MFPCreateMediaPlayer")
	procMFStartup       = mfplatDLL.NewProc("MFStartup")
	procMFShutdown      = mfplatDLL.NewProc("MFShutdown")
	procCoInitializeEx  = ole32DLL.NewProc("CoInitializeEx")
	procCoUninitialize  = ole32DLL.NewProc("CoUninitialize")
	mfCOMInitialized    bool
)

func initVideoPaths(appRoot string) {
	videoEngineDir = filepath.Join(appRoot, "video-engine")
	videoRootDir = filepath.Join(videoEngineDir, "stable-diffusion-cpp")
	videoModelDir = filepath.Join(modelDir, "Wan2.2-TI2V-5B-Q8_0")
	videoOutputDir = filepath.Join(outputDir(), "Videos")
	videoReferencePath = filepath.Join(appRoot, "video-reference.txt")
	_ = os.MkdirAll(videoEngineDir, 0755)
	_ = os.MkdirAll(videoModelDir, 0755)
	_ = os.MkdirAll(videoOutputDir, 0755)
	videoCLIPath = locateExecutable(videoRootDir, "sd-cli.exe")
	if b, err := os.ReadFile(videoReferencePath); err == nil {
		videoReferenceImage = strings.TrimSpace(string(b))
	}
	if b, err := os.ReadFile(filepath.Join(appRoot, "last-video.txt")); err == nil {
		lastVideoOutput = strings.TrimSpace(string(b))
	}
}

func createVideoControls(add func(int, string, string, uintptr) uintptr, label func(string) uintptr) {
	add(idTabStudio, "BUTTON", "Bildgenerator", wsTabStop|bsPushButton)
	add(idTabVideo, "BUTTON", "Videogenerator", wsTabStop|bsPushButton)
	videoSectionLabel = label("Lokale Videoerstellung mit Wan 2.2")
	add(idVideoModelSelect, "BUTTON", "Videomodell auswählen", wsTabStop|bsPushButton)
	add(idVideoEngine, "BUTTON", "Videoengine installieren", wsTabStop|bsPushButton)
	add(idVideoModelInstall, "BUTTON", "Videomodell installieren", wsTabStop|bsPushButton)
	add(idVideoModelUninstall, "BUTTON", "Videomodell deinstallieren", wsTabStop|bsPushButton)
	videoPromptLabel = label("Videoprompt")
	add(idVideoPrompt, "EDIT", "", wsBorder|wsVScroll|esMultiline|esAutoVScroll|esWantReturn|wsTabStop)
	videoAspectLabel = label("Seitenverhältnis")
	add(idVideoAspect, "COMBOBOX", "", wsTabStop|cbDropDownList)
	for _, aspect := range []string{"16:9", "9:16"} {
		p, _ := syscall.UTF16PtrFromString(aspect)
		procSend.Call(controls[idVideoAspect], cbAddString, 0, uintptr(unsafe.Pointer(p)))
	}
	procSend.Call(controls[idVideoAspect], cbSetCurSel, 0, 0)
	videoResolutionLabel = label("Auflösung")
	add(idVideoResolution, "COMBOBOX", "", wsTabStop|cbDropDownList)
	updateVideoResolutionChoices()
	videoDurationLabel = label("Dauer")
	add(idVideoDuration, "COMBOBOX", "", wsTabStop|cbDropDownList)
	for _, v := range []string{"3 Sekunden", "4 Sekunden", "5 Sekunden", "6 Sekunden", "8 Sekunden"} {
		p, _ := syscall.UTF16PtrFromString(v)
		procSend.Call(controls[idVideoDuration], cbAddString, 0, uintptr(unsafe.Pointer(p)))
	}
	procSend.Call(controls[idVideoDuration], cbSetCurSel, 1, 0)
	add(idVideoPickImage, "BUTTON", "Startbild auswählen …", wsTabStop|bsPushButton)
	add(idVideoClearImage, "BUTTON", "Startbild entfernen", wsTabStop|bsPushButton)
	add(idVideoImagePath, "STATIC", "Kein Startbild ausgewählt · optional für Text-zu-Video", 0)
	videoImagePreviewLabel = label("Startbildvorschau")
	add(idVideoImagePreview, "STATIC", "Kein Startbild ausgewählt", wsBorder|ssBitmap)
	add(idVideoGenerate, "BUTTON", "Video generieren", wsTabStop|bsPushButton)
	videoPreviewLabel = label("Videovorschau · Wiedergabe direkt in Flux Studio AI")
	add(idVideoPreview, "STATIC", "Noch kein Video erzeugt", wsBorder|ssBlackRect)
	add(idVideoOpen, "BUTTON", "Video-Datei öffnen", wsTabStop|bsPushButton)
	add(idVideoStatus, "STATIC", "WanGP ist noch nicht installiert. Klicke zuerst auf „WanGP installieren“.", 0)
	for _, id := range []int{idVideoModelSelect, idVideoEngine, idVideoModelInstall, idVideoModelUninstall, idVideoPrompt, idVideoAspect, idVideoResolution, idVideoDuration, idVideoPickImage, idVideoClearImage, idVideoImagePath, idVideoImagePreview, idVideoGenerate, idVideoPreview, idVideoOpen, idVideoStatus} {
		if h := controls[id]; h != 0 {
			procShow.Call(h, 0)
		}
	}
	for _, id := range []int{idTabStudio, idTabVideo} {
		if h := controls[id]; h != 0 {
			procShow.Call(h, 1)
		}
	}
	for _, h := range []uintptr{videoSectionLabel, videoPromptLabel, videoAspectLabel, videoResolutionLabel, videoDurationLabel, videoPreviewLabel, videoImagePreviewLabel} {
		if h != 0 {
			procShow.Call(h, 0)
		}
	}
	if videoReferenceImage != "" && fileExists(videoReferenceImage) {
		setText(idVideoImagePath, videoReferenceImage)
	}
}

func videoTabActive() bool { return activeVideoTab }

func setActiveTab(video bool) {
	activeVideoTab = video
	studioOnly := []int{
		idModelSelect, idChatModelSelect, idInstallChat, idInstallImage, idAspectRatio,
		idModelInfo, idStatus, idChatHistory, idChatInput, idSendChat, idClearChat,
		idSourcePreview, idOutputPreview, idPickImage, idClearImage, idImagePath,
		idResolution, idGenerate, idOpenLast, idOpenOutput,
	}
	videoOnly := []int{
		idVideoModelSelect, idVideoEngine, idVideoModelInstall, idVideoModelUninstall, idVideoPrompt,
		idVideoAspect, idVideoResolution, idVideoDuration, idVideoPickImage, idVideoClearImage,
		idVideoImagePath, idVideoImagePreview, idVideoGenerate, idVideoPreview, idVideoOpen, idVideoStatus,
	}
	show := func(ids []int, visible bool) {
		cmd := uintptr(0)
		if visible {
			cmd = 1
		}
		for _, id := range ids {
			if h := controls[id]; h != 0 {
				procShow.Call(h, cmd)
			}
		}
	}
	show(studioOnly, !video)
	show(videoOnly, video)
	setLabelVisible := func(h uintptr, visible bool) {
		if h == 0 {
			return
		}
		cmd := uintptr(0)
		if visible {
			cmd = 1
		}
		procShow.Call(h, cmd)
	}
	for _, h := range []uintptr{labelChatHistory, labelChatInput, labelSourcePreview, labelOutputPreview, labelImageAspect, labelImageResolution} {
		setLabelVisible(h, !video)
	}
	for _, h := range []uintptr{videoSectionLabel, videoPromptLabel, videoAspectLabel, videoResolutionLabel, videoDurationLabel, videoPreviewLabel, videoImagePreviewLabel} {
		setLabelVisible(h, video)
	}
	setLabelVisible(labelDiagnostics, true)
	if h := controls[idTabStudio]; h != 0 {
		procShow.Call(h, 1)
	}
	if h := controls[idTabVideo]; h != 0 {
		procShow.Call(h, 1)
	}
	var rc rect
	procGetClientRect.Call(mainHWND, uintptr(unsafe.Pointer(&rc)))
	w, h := int(rc.Right-rc.Left), int(rc.Bottom-rc.Top)
	if w < 1 {
		w = 1480
	}
	if h < 1 {
		h = 1000
	}
	layoutControls(w, h)
	if video {
		if videoReferenceImage != "" && fileExists(videoReferenceImage) {
			setPreview(idVideoImagePreview, videoReferenceImage)
		} else {
			setPreview(idVideoImagePreview, "")
		}
	}
	if video && !videoModelsLoaded {
		go loadVideoModels()
	}
}

func videoActionControlIDs() []int {
	return []int{
		idVideoModelSelect, idVideoEngine, idVideoModelInstall, idVideoModelUninstall, idVideoPrompt,
		idVideoAspect, idVideoResolution, idVideoDuration, idVideoPickImage, idVideoClearImage,
		idVideoGenerate, idVideoOpen,
	}
}

func layoutVideoControls(w, h int) {
	const margin = 22
	top := 18
	move := func(id, x, y, cw, ch int) {
		if v := controls[id]; v != 0 {
			procMoveWindow.Call(v, uintptr(x), uintptr(y), uintptr(cw), uintptr(ch), 1)
		}
	}
	moveHandle(titleHWND, margin, top, 340, 28)
	move(idGPUInfo, margin+350, top+2, w-2*margin-350, 26)
	move(idRuntimeInfo, margin, top+28, 330, 22)
	move(idChatLamp, margin+340, top+28, 310, 22)
	move(idImageLamp, margin+660, top+28, 360, 22)
	rowY := top + 62
	x := margin
	move(idVideoModelSelect, x, rowY+1, 220, 32)
	x += 228
	move(idVideoModelInstall, x, rowY+1, 190, 32)
	x += 198
	move(idVideoModelUninstall, x, rowY+1, 170, 32)
	x += 178
	move(idVideoEngine, x, rowY+1, 160, 32)
	x += 168
	move(idCheckGPU, x, rowY+1, 110, 32)
	move(idTabStudio, w-margin-278, rowY+1, 132, 32)
	move(idTabVideo, w-margin-138, rowY+1, 138, 32)
	move(idVideoStatus, margin, rowY+38, w-2*margin, 24)
	bodyY := rowY + 92
	bodyH := h - bodyY - 142
	if bodyH < 270 {
		bodyH = 270
	}
	leftW := int(float64(w-3*margin) * 0.53)
	rightW := w - 3*margin - leftW
	rightX := margin + leftW + margin
	moveHandle(videoSectionLabel, margin, bodyY, leftW, 20)
	moveHandle(videoPromptLabel, margin, bodyY+22, leftW, 20)
	move(idVideoPrompt, margin, bodyY+44, leftW, bodyH-166)
	fieldY := bodyY + bodyH - 118
	moveHandle(videoAspectLabel, margin, fieldY, 100, 18)
	move(idVideoAspect, margin, fieldY+20, 100, 130)
	moveHandle(videoResolutionLabel, margin+110, fieldY, 190, 18)
	move(idVideoResolution, margin+110, fieldY+20, 190, 130)
	moveHandle(videoDurationLabel, margin+310, fieldY, 100, 18)
	move(idVideoDuration, margin+310, fieldY+20, 110, 130)
	move(idVideoPickImage, margin+430, fieldY+20, 170, 32)
	move(idVideoClearImage, margin+608, fieldY+20, 150, 32)
	move(idVideoImagePath, margin, fieldY+56, leftW-15, 20)
	// The right preview column shows the uploaded source frame above the generated video.
	sourcePreviewH := bodyH / 4
	if sourcePreviewH < 92 {
		sourcePreviewH = 92
	}
	if sourcePreviewH > 168 {
		sourcePreviewH = 168
	}
	moveHandle(videoImagePreviewLabel, rightX, bodyY, rightW, 20)
	move(idVideoImagePreview, rightX, bodyY+22, rightW, sourcePreviewH)
	videoLabelY := bodyY + 22 + sourcePreviewH + 10
	moveHandle(videoPreviewLabel, rightX, videoLabelY, rightW, 20)
	videoY := videoLabelY + 22
	videoBottom := bodyY + bodyH - 48
	videoH := videoBottom - videoY
	if videoH < 96 {
		videoH = 96
	}
	move(idVideoPreview, rightX, videoY, rightW, videoH)
	move(idVideoGenerate, rightX, bodyY+bodyH-40, 180, 34)
	move(idVideoOpen, rightX+190, bodyY+bodyH-40, 180, 34)
	logY := h - 112
	move(idLog, margin, logY, w-2*margin-210, 88)
	move(idDebugSave, w-margin-200, logY+22, 200, 36)
	moveHandle(labelDiagnostics, margin, logY-22, 250, 20)
}

func handleVideoCommand(id int) {
	switch id {
	case idVideoModelSelect:
		showVideoModelMenu()
	case idVideoEngine:
		startInstallVideoEngine()
	case idVideoModelInstall:
		startInstallVideoModel()
	case idVideoModelUninstall:
		startUninstallVideoModel()
	case idVideoPickImage:
		pickVideoReference()
	case idVideoClearImage:
		videoReferenceImage = ""
		_ = os.Remove(videoReferencePath)
		setText(idVideoImagePath, "Kein Startbild ausgewählt · optional für Text-zu-Video")
		setPreview(idVideoImagePreview, "")
		setVideoStatus("Startbild entfernt. Text-zu-Video ist ausgewählt.")
	case idVideoGenerate:
		startVideoGeneration()
	case idVideoOpen:
		if lastVideoOutput == "" {
			showMessage("Flux Studio AI", "In dieser Sitzung wurde noch kein Video erzeugt.")
		} else {
			openPath(lastVideoOutput)
		}
	}
}

func setVideoStatus(s string) {
	videoStateMu.Lock()
	videoUIStatus = s
	videoStateMu.Unlock()
	if mainHWND != 0 {
		procPost.Call(mainHWND, wmAppVideoUpdate, 0, 0)
	}
}

func applyVideoUIUpdate() {
	videoStateMu.Lock()
	status := videoUIStatus
	pending := videoPendingOutput
	videoPendingOutput = ""
	videoStateMu.Unlock()
	if status != "" {
		setText(idVideoStatus, status)
	}
	if pending != "" {
		lastVideoOutput = pending
		_ = os.WriteFile(filepath.Join(appRoot, "last-video.txt"), []byte(pending), 0644)
		setText(idVideoPreview, "Video wird geladen …")
		if err := playVideoInWindow(pending); err != nil {
			setText(idVideoPreview, "Video konnte nicht eingebettet abgespielt werden. Datei kann separat geöffnet werden.")
			appendLog("Video-Player: " + err.Error() + "\r\n")
		} else {
			setText(idVideoPreview, "")
			setVideoStatus("Video fertig. Wiedergabe läuft direkt im Flux-Studio-Fenster.")
		}
	}
}

func pickVideoReference() {
	filterWords := []string{"Bilddateien (*.png;*.jpg;*.jpeg)", "*.png;*.jpg;*.jpeg", "Alle Dateien (*.*)", "*.*"}
	var filterBuf []uint16
	for _, part := range filterWords {
		filterBuf = append(filterBuf, utf16.Encode([]rune(part))...)
		filterBuf = append(filterBuf, 0)
	}
	filterBuf = append(filterBuf, 0)
	var buf [32768]uint16
	title, _ := syscall.UTF16PtrFromString("Startbild für die Videogenerierung auswählen")
	of := openFileName{StructSize: uint32(unsafe.Sizeof(openFileName{})), HwndOwner: mainHWND, Filter: &filterBuf[0], File: &buf[0], MaxFile: uint32(len(buf)), Title: title, Flags: ofNFileMustExist | ofNPathMustExist | ofNExplorer | ofNNoChangeDir}
	r, _, _ := procOpenFile.Call(uintptr(unsafe.Pointer(&of)))
	if r == 0 {
		return
	}
	path := syscall.UTF16ToString(buf[:])
	if !fileExists(path) {
		showMessage("Startbild nicht lesbar", "Die ausgewählte Bilddatei ist nicht erreichbar.")
		return
	}
	videoReferenceImage = path
	_ = os.WriteFile(videoReferencePath, []byte(videoReferenceImage), 0644)
	setText(idVideoImagePath, videoReferenceImage)
	setPreview(idVideoImagePreview, videoReferenceImage)
	setVideoStatus("Startbild ausgewählt und in der Vorschau angezeigt. Dieses Bild wird als Ausgangsframe für die Videogenerierung verwendet.")
	appendLog("Video-Startbild ausgewählt: " + videoReferenceImage + "\r\n")
}

const (
	nativeVideoRuntimeFallbackTag = "master-1221-9e2415c"
	nativeVideoRuntimeFallbackZIP = "sd-master-9e2415c-bin-win-vulkan-x64.zip"
	videoModelID                  = "wan22-ti2v-5b-q8_0"
	videoModelDisplayName         = "Wan 2.2 TI2V 5B Q8_0"
)

type videoWeightFile struct {
	Role     string
	FileName string
	URL      string
	SHA256   string
	MinSize  int64
}

var videoWeightFiles = []videoWeightFile{
	{
		Role:     "Diffusionsmodell",
		FileName: "Wan2.2-TI2V-5B-Q8_0.gguf",
		URL:      "https://huggingface.co/QuantStack/Wan2.2-TI2V-5B-GGUF/resolve/57437632ddd08bdcbd1508c866aa22e126ed51d2/Wan2.2-TI2V-5B-Q8_0.gguf",
		SHA256:   "57bece983817ab2f957546683bb670f13be7d99022d45674840cd999a050ea8f",
		MinSize:  5_200_000_000,
	},
	{
		Role:     "Wan-2.2-VAE",
		FileName: "wan2.2_vae.safetensors",
		URL:      "https://huggingface.co/Comfy-Org/Wan_2.2_ComfyUI_Repackaged/resolve/8441d066add15eae8d84f42aa6d9c45417973ce6/split_files/vae/wan2.2_vae.safetensors",
		SHA256:   "e40321bd36b9709991dae2530eb4ac303dd168276980d3e9bc4b6e2b75fed156",
		MinSize:  1_300_000_000,
	},
	{
		Role:     "T5-Textencoder Q4_K_M",
		FileName: "umt5-xxl-encoder-Q4_K_M.gguf",
		URL:      "https://huggingface.co/city96/umt5-xxl-encoder-gguf/resolve/0e9a7657447c3a2215edf3a7c5a081633102d19c/umt5-xxl-encoder-Q4_K_M.gguf",
		SHA256:   "17cf97a5bbbc60a646d6105b832b6f657ce904a8a1ad970e4b59df0c67584a40",
		MinSize:  3_400_000_000,
	},
}

type nativeVideoRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		Size   int64  `json:"size"`
		Digest string `json:"digest"`
	} `json:"assets"`
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func formatVideoBytes(n int64) string {
	if n < 0 {
		return "unbekannte Größe"
	}
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.2f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func videoModelWeightPath(fileName string) string {
	return filepath.Join(videoModelDir, fileName)
}

func videoModelFilesPresent() bool {
	for _, weight := range videoWeightFiles {
		st, err := os.Stat(videoModelWeightPath(weight.FileName))
		if err != nil || st.IsDir() || st.Size() < weight.MinSize {
			return false
		}
	}
	return true
}

func hashFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func checkVideoWeight(path string, weight videoWeightFile) (bool, error) {
	st, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if st.IsDir() || st.Size() < weight.MinSize {
		return false, nil
	}
	got, err := hashFileSHA256(path)
	if err != nil {
		return false, err
	}
	return strings.EqualFold(got, weight.SHA256), nil
}

func latestNativeVideoRuntimeAsset() (downloadURL, releaseTag, digest string, size int64, err error) {
	const apiURL = "https://api.github.com/repos/leejet/stable-diffusion.cpp/releases/latest"
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return "", "", "", 0, err
	}
	req.Header.Set("User-Agent", "FluxStudio-AI-NativeVideo/1.0")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, requestErr := (&http.Client{Timeout: 40 * time.Second}).Do(req)
	if requestErr == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var release nativeVideoRelease
			if decodeErr := json.NewDecoder(resp.Body).Decode(&release); decodeErr == nil {
				for _, asset := range release.Assets {
					name := strings.ToLower(asset.Name)
					if strings.Contains(name, "bin-win-vulkan-x64.zip") && asset.URL != "" {
						return asset.URL, release.TagName, asset.Digest, asset.Size, nil
					}
				}
				err = errors.New("Im neuesten Release wurde kein Windows-x64-Vulkan-Paket gefunden.")
			} else {
				err = decodeErr
			}
		} else {
			err = fmt.Errorf("GitHub-Release-API antwortet mit HTTP %d", resp.StatusCode)
		}
	} else {
		err = requestErr
	}
	// Fallback auf ein fest versioniertes, offizielles Windows-Vulkan-Paket.
	fallback := "https://github.com/leejet/stable-diffusion.cpp/releases/download/" + nativeVideoRuntimeFallbackTag + "/" + nativeVideoRuntimeFallbackZIP
	return fallback, nativeVideoRuntimeFallbackTag, "", 0, fmt.Errorf("Release-Abfrage nicht möglich (%v); verwende fest versioniertes Paket %s", err, nativeVideoRuntimeFallbackTag)
}

func ensureNativeVideoRuntime(progress func(string)) error {
	if videoRootDir == "" {
		videoRootDir = filepath.Join(videoEngineDir, "stable-diffusion-cpp")
	}
	if videoCLIPath == "" || !fileExists(videoCLIPath) {
		videoCLIPath = locateExecutable(videoRootDir, "sd-cli.exe")
	}
	if videoCLIPath != "" && fileExists(videoCLIPath) {
		return nil
	}
	if progress != nil {
		progress("Lade native Windows-Vulkan-Videoengine herunter …")
	}
	if err := os.MkdirAll(videoRootDir, 0755); err != nil {
		return fmt.Errorf("Videoengine-Ordner konnte nicht angelegt werden: %w", err)
	}
	assetURL, releaseTag, digest, expectedSize, releaseErr := latestNativeVideoRuntimeAsset()
	if releaseErr != nil {
		appendLog("Hinweis: " + releaseErr.Error() + "\r\n")
	}
	zipPath := filepath.Join(videoEngineDir, "stable-diffusion-cpp-win-vulkan.zip")
	if err := downloadFile(assetURL, zipPath, func(done, total int64) {
		if total <= 0 {
			total = expectedSize
		}
		if progress != nil {
			if total > 0 {
				progress(fmt.Sprintf("Lade native Vulkan-Videoengine · %s / %s (%.0f%%)", formatVideoBytes(done), formatVideoBytes(total), float64(done)*100/float64(total)))
			} else {
				progress("Lade native Vulkan-Videoengine · " + formatVideoBytes(done))
			}
		}
	}); err != nil {
		return fmt.Errorf("Download der nativen Windows-Videoengine fehlgeschlagen: %w", err)
	}
	if strings.HasPrefix(strings.ToLower(digest), "sha256:") {
		got, err := hashFileSHA256(zipPath)
		if err != nil {
			return err
		}
		want := strings.TrimPrefix(strings.ToLower(digest), "sha256:")
		if !strings.EqualFold(got, want) {
			_ = os.Remove(zipPath)
			return errors.New("SHA256-Prüfung der nativen Videoengine fehlgeschlagen; ZIP wurde verworfen.")
		}
		appendLog("SHA256 der nativen Videoengine geprüft: " + got + "\r\n")
	} else {
		appendLog("Hinweis: Das GitHub-Release stellt für das native Videoengine-Archiv keinen SHA256-Digest bereit.\r\n")
	}
	if progress != nil {
		progress("Entpacke native Windows-Vulkan-Videoengine …")
	}
	if err := extractZip(zipPath, videoRootDir); err != nil {
		return fmt.Errorf("Videoengine-Archiv konnte nicht entpackt werden: %w", err)
	}
	_ = os.Remove(zipPath)
	videoCLIPath = locateExecutable(videoRootDir, "sd-cli.exe")
	if videoCLIPath == "" {
		return errors.New("Das Windows-Vulkan-Paket enthält keine sd-cli.exe. Das Archiv wurde nicht als gültige Videoengine akzeptiert.")
	}
	appendLog("Native Videoengine installiert: " + videoCLIPath + " · Release " + releaseTag + "\r\n")
	if progress != nil {
		progress("Native Windows-Vulkan-Videoengine ist installiert. Keine Python- oder Git-Installation nötig.")
	}
	return nil
}

func startInstallVideoEngine() {
	if !beginBusy() {
		return
	}
	go func() {
		defer endBusy()
		setVideoStatus("Prüfe native Windows-Vulkan-Videoengine …")
		if err := ensureNativeVideoRuntime(setVideoStatus); err != nil {
			setVideoStatus("Installation der nativen Videoengine fehlgeschlagen: " + err.Error())
			appendLog("FEHLER native Videoengine: " + err.Error() + "\r\n")
			return
		}
		setVideoStatus("Native C++/Vulkan-Videoengine ist bereit. Python und Git werden nicht benötigt.")
	}()
}

func installOneVideoWeight(weight videoWeightFile, index, count int) error {
	path := videoModelWeightPath(weight.FileName)
	if progressOK, err := checkVideoWeight(path, weight); err != nil {
		return fmt.Errorf("Modellprüfung für %s fehlgeschlagen: %w", weight.FileName, err)
	} else if progressOK {
		appendLog("Videogewicht bereits vorhanden und SHA256-geprüft: " + weight.FileName + "\r\n")
		return nil
	}
	if fileExists(path) {
		appendLog("Ungültige oder unvollständige Videodatei wird erneut geladen: " + path + "\r\n")
		_ = os.Remove(path)
	}
	setVideoStatus(fmt.Sprintf("Videomodell wird installiert · Datei %d/%d: %s", index, count, weight.Role))
	err := downloadFile(weight.URL, path, func(done, total int64) {
		if total > 0 {
			setVideoStatus(fmt.Sprintf("Videomodell wird installiert · %s · %s / %s (%.0f%%)", weight.Role, formatVideoBytes(done), formatVideoBytes(total), float64(done)*100/float64(total)))
		} else {
			setVideoStatus(fmt.Sprintf("Videomodell wird installiert · %s · %s", weight.Role, formatVideoBytes(done)))
		}
	})
	if err != nil {
		return fmt.Errorf("Download von %s fehlgeschlagen: %w", weight.FileName, err)
	}
	setVideoStatus("Prüfe heruntergeladene Datei: " + weight.FileName)
	got, err := hashFileSHA256(path)
	if err != nil {
		return err
	}
	if !strings.EqualFold(got, weight.SHA256) {
		_ = os.Remove(path)
		return fmt.Errorf("SHA256 stimmt bei %s nicht überein. Die fehlerhafte Datei wurde gelöscht.", weight.FileName)
	}
	appendLog(fmt.Sprintf("Videogewicht geladen und SHA256 geprüft: %s (%s)\r\n", weight.FileName, got))
	return nil
}

func loadVideoModels() {
	loadVideoModelsInternal()
}

func loadVideoModelsInternal() {
	videoStateMu.Lock()
	videoModels = []videoModelInfo{{
		ModelType:          videoModelID,
		Name:               videoModelDisplayName,
		Description:        "Lokales Wan 2.2 TI2V 5B Modell · Q8_0 · Text-zu-Video und Bild-zu-Video · Vulkan · Zielbudget bis 15 GiB",
		Available:          videoModelFilesPresent(),
		Availability:       "noch nicht installiert · lokaler Download verfügbar",
		TextToVideo:        true,
		ImageToVideo:       true,
		AudioOutput:        false,
		Inputs:             []string{"prompt", "optional image"},
		Outputs:            []string{"video/avi"},
		AllowedResolutions: []string{},
		LockResolutions:    false,
	}}
	videoModelsLoaded = true
	if selectedVideoModel == "" {
		selectedVideoModel = videoModelID
		selectedVideoModelName = videoModelDisplayName
	}
	videoStateMu.Unlock()
	updateVideoModelStatus()
	updateVideoResolutionChoices()
	if videoModelFilesPresent() {
		appendLog("Lokales Videomodell vollständig vorhanden: " + videoModelDir + "\r\n")
	}
}

func updateVideoModelStatus() {
	installed := videoModelFilesPresent()
	name := selectedVideoModelName
	if name == "" {
		name = videoModelDisplayName
	}
	if installed {
		setText(idVideoStatus, "Videomodell: "+name+" · lokal installiert")
	} else {
		setText(idVideoStatus, "Videomodell: "+name+" · noch nicht installiert")
	}
}

func showVideoModelMenu() {
	if !videoModelsLoaded {
		loadVideoModelsInternal()
	}
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)
	label := videoModelDisplayName
	if videoModelFilesPresent() {
		label += "  [lokal installiert]"
	} else {
		label += "  [Download verfügbar]"
	}
	flags := uintptr(mfString | mfChecked)
	p, _ := syscall.UTF16PtrFromString(label)
	procAppendMenu.Call(menu, flags, uintptr(videoMenuBase), uintptr(unsafe.Pointer(p)))
	var r rect
	if h := controls[idVideoModelSelect]; h != 0 {
		procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	}
	chosen, _, _ := procTrackPopupMenu.Call(menu, tpmReturnCmd, uintptr(r.Left), uintptr(r.Bottom), 0, mainHWND, 0)
	procPost.Call(mainHWND, wmNull, 0, 0)
	if int(chosen) == videoMenuBase {
		selectedVideoModel = videoModelID
		selectedVideoModelName = videoModelDisplayName
		updateVideoModelStatus()
		updateVideoResolutionChoices()
		appendLog("Videomodell ausgewählt: " + videoModelDisplayName + "\r\n")
	}
}

func startUninstallVideoModel() {
	if !beginBusy() {
		return
	}
	if !confirmModelRemoval("Videomodell deinstallieren", "Soll Wan 2.2 TI2V 5B Q8_0 einschließlich seiner Modellgewichte aus dem Flux-Studio-Modellordner entfernt werden?\r\n\r\nDie native Videoengine, erzeugte Videos, Startbilder und Projekte bleiben erhalten. Der ältere Q4_0-Modellordner wird ebenfalls entfernt, sofern er noch vorhanden ist.") {
		endBusy()
		return
	}
	go func() {
		defer endBusy()
		legacyDir := filepath.Join(modelDir, "Wan2.2-TI2V-5B-Q4_0")
		for _, dir := range []string{videoModelDir, legacyDir} {
			clean := filepath.Clean(dir)
			base := filepath.Clean(modelDir) + string(os.PathSeparator)
			if !strings.HasPrefix(clean+string(os.PathSeparator), base) {
				setVideoStatus("Sicherheitsprüfung fehlgeschlagen: Modellpfad liegt außerhalb des Modellordners.")
				return
			}
			if err := os.RemoveAll(clean); err != nil {
				setVideoStatus("Videomodell konnte nicht vollständig entfernt werden: " + err.Error())
				appendLog("FEHLER Video-Deinstallation: " + err.Error() + "\r\n")
				return
			}
		}
		setVideoStatus("Wan 2.2 TI2V 5B Q8_0 wurde deinstalliert. Die Videoengine und deine Ausgaben bleiben erhalten.")
		appendLog("Videomodell Q8_0 und alter Q4_0-Modellordner deinstalliert. Videoengine und Ausgaben blieben erhalten.\r\n")
		loadVideoModelsInternal()
	}()
}

func selectedVideoResolution() string {
	res := selectedCombo(idVideoResolution)
	if res < 0 || res >= len(videoResolutionOptions) {
		res = 0
	}
	if len(videoResolutionOptions) == 0 {
		return "832x480"
	}
	opt := videoResolutionOptions[res]
	return fmt.Sprintf("%dx%d", opt.Width, opt.Height)
}

func parseVideoResolution(value string) (resolutionOption, bool) {
	value = strings.TrimSpace(strings.ToLower(value))
	value = strings.ReplaceAll(value, "×", "x")
	value = strings.ReplaceAll(value, " ", "")
	parts := strings.Split(value, "x")
	if len(parts) != 2 {
		return resolutionOption{}, false
	}
	w, errW := strconv.Atoi(strings.TrimSpace(parts[0]))
	h, errH := strconv.Atoi(strings.TrimSpace(parts[1]))
	if errW != nil || errH != nil || w < 64 || h < 64 || w%16 != 0 || h%16 != 0 {
		return resolutionOption{}, false
	}
	return resolutionOption{Width: w, Height: h}, true
}

func resolutionMatchesAspect(opt resolutionOption, aspect string) bool {
	if opt.Width <= 0 || opt.Height <= 0 {
		return false
	}
	target := 16.0 / 9.0
	if aspect == "9:16" {
		target = 9.0 / 16.0
	}
	ratio := float64(opt.Width) / float64(opt.Height)
	return ratio > target*0.91 && ratio < target*1.09
}

func updateVideoResolutionChoices() {
	aspect := selectedComboText(idVideoAspect)
	if aspect == "" {
		aspect = "16:9"
	}
	defaults := map[string][]resolutionOption{
		"16:9": {{Width: 768, Height: 432}, {Width: 1024, Height: 576}, {Width: 1280, Height: 720}},
		"9:16": {{Width: 432, Height: 768}, {Width: 576, Height: 1024}, {Width: 720, Height: 1280}},
	}
	options := append([]resolutionOption(nil), defaults[aspect]...)
	videoResolutionOptions = options
	labels := make([]string, 0, len(options))
	for _, opt := range options {
		labels = append(labels, fmt.Sprintf("%d × %d", opt.Width, opt.Height))
	}
	fillComboItems(idVideoResolution, labels, 1)
}

func selectedVideoDuration() int {
	values := []int{3, 4, 5, 6, 8}
	idx := selectedCombo(idVideoDuration)
	if idx < 0 || idx >= len(values) {
		idx = 1
	}
	return values[idx]
}

func startInstallVideoModel() {
	if selectedVideoModel == "" {
		selectedVideoModel = videoModelID
		selectedVideoModelName = videoModelDisplayName
	}
	if selectedVideoModel != videoModelID {
		showMessage("Videomodell installieren", "Das ausgewählte Modell ist in dieser Version nicht verfügbar.")
		return
	}
	if !beginBusy() {
		return
	}
	go func() {
		defer endBusy()
		setVideoStatus("Installiere native Videoengine und lokales Wan 2.2 Modell …")
		if err := ensureNativeVideoRuntime(setVideoStatus); err != nil {
			setVideoStatus("Videoengine-Installation fehlgeschlagen: " + err.Error())
			appendLog("FEHLER native Videoengine: " + err.Error() + "\r\n")
			return
		}
		if err := os.MkdirAll(videoModelDir, 0755); err != nil {
			setVideoStatus("Modellordner konnte nicht angelegt werden: " + err.Error())
			return
		}
		total := len(videoWeightFiles)
		for i, weight := range videoWeightFiles {
			if err := installOneVideoWeight(weight, i+1, total); err != nil {
				setVideoStatus("Videomodell-Installation fehlgeschlagen: " + err.Error())
				appendLog("FEHLER Videomodell: " + err.Error() + "\r\n")
				return
			}
		}
		loadVideoModelsInternal()
		setVideoStatus("Wan 2.2 TI2V 5B Q8_0 ist lokal installiert und SHA256-geprüft. Keine Python- oder Git-Installation erforderlich.")
		appendLog("Wan 2.2 TI2V 5B Q8_0 vollständig installiert: " + videoModelDir + "\r\n")
	}()
}

func selectedVideoFrameCount(seconds int) (int, error) {
	if seconds < 3 || seconds > 5 {
		return 0, errors.New("Wan 2.2 TI2V 5B ist mit der nativen Ein-Chunk-Konfiguration auf bis zu fünf Sekunden ausgelegt. Bitte wähle drei, vier oder fünf Sekunden.")
	}
	// Wan video temporal compression expects 4*k+1 frames; 16 fps is used.
	frames := seconds*16 + 1
	if (frames-1)%4 != 0 {
		return 0, fmt.Errorf("Ungültige Frame-Anzahl für Wan: %d", frames)
	}
	return frames, nil
}

func startVideoGeneration() {
	prompt := strings.TrimSpace(textOf(idVideoPrompt))
	if prompt == "" {
		showMessage("Videoprompt fehlt", "Beschreibe zuerst, welches Video erzeugt werden soll.")
		return
	}
	if selectedVideoModel == "" {
		selectedVideoModel = videoModelID
		selectedVideoModelName = videoModelDisplayName
	}
	if selectedVideoModel != videoModelID {
		showMessage("Videomodell fehlt", "Wähle das installierbare Wan 2.2 TI2V 5B Modell aus.")
		return
	}
	if !videoModelFilesPresent() {
		showMessage("Videomodell nicht installiert", "Klicke zuerst auf „Videomodell installieren“. Das Modell wird lokal heruntergeladen.")
		return
	}
	resolution := selectedVideoResolution()
	res, ok := parseVideoResolution(resolution)
	if !ok {
		showMessage("Videoformat ungültig", "Die ausgewählte Auflösung ist für das Videomodell nicht gültig.")
		return
	}
	frames, frameErr := selectedVideoFrameCount(selectedVideoDuration())
	if frameErr != nil {
		showMessage("Videodauer nicht unterstützt", frameErr.Error())
		return
	}
	if videoReferenceImage != "" && !fileExists(videoReferenceImage) {
		showMessage("Startbild nicht gefunden", "Das gespeicherte Startbild ist nicht mehr vorhanden. Wähle bitte ein neues Bild oder entferne das Startbild.")
		return
	}
	if !beginBusy() {
		return
	}
	promptCopy := prompt
	imagePath := videoReferenceImage
	modelName := selectedVideoModelName
	outPath := filepath.Join(videoOutputDir, "FluxStudioAI_"+time.Now().Format("20060102_150405")+".avi")
	args := []string{
		"-M", "vid_gen",
		"--diffusion-model", videoModelWeightPath(videoWeightFiles[0].FileName),
		"--vae", videoModelWeightPath(videoWeightFiles[1].FileName),
		"--t5xxl", videoModelWeightPath(videoWeightFiles[2].FileName),
		"-p", promptCopy,
		"--cfg-scale", "6.0",
		"--sampling-method", "euler",
		"--steps", "20",
		"-W", strconv.Itoa(res.Width),
		"-H", strconv.Itoa(res.Height),
		"--video-frames", strconv.Itoa(frames),
		"--fps", "16",
		"--flow-shift", "3.0",
		"--diffusion-fa",
		"--offload-to-cpu",
		"--vae-tiling",
		"-o", outPath,
	}
	if imagePath != "" {
		args = append(args, "-i", imagePath)
	}
	go func() {
		defer endBusy()
		setVideoStatus("Beende den Chatserver und starte die lokale Wan 2.2 Videogenerierung …")
		stopChatServer()
		if err := ensureNativeVideoRuntime(setVideoStatus); err != nil {
			setVideoStatus("Native Videoengine ist nicht verfügbar: " + err.Error())
			appendLog("FEHLER Videoengine-Start: " + err.Error() + "\r\n")
			return
		}
		appendLog("\r\nNative Videogenerierung über stable-diffusion.cpp\r\nModell: " + modelName + "\r\nAuflösung: " + resolution + " · Dauer: " + strconv.Itoa(selectedVideoDuration()) + " s · Frames: " + strconv.Itoa(frames) + "\r\nPrompt: " + promptCopy + "\r\n")
		cmd := exec.Command(videoCLIPath, args...)
		cmd.Dir = filepath.Dir(videoCLIPath)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			setVideoStatus("Videoausgabe konnte nicht geöffnet werden: " + err.Error())
			return
		}
		stderr, err := cmd.StderrPipe()
		if err != nil {
			setVideoStatus("Video-Fehlerausgabe konnte nicht geöffnet werden: " + err.Error())
			return
		}
		if err := cmd.Start(); err != nil {
			setVideoStatus("Native Videogenerierung konnte nicht gestartet werden: " + err.Error())
			appendLog("FEHLER sd-cli Start: " + err.Error() + "\r\n")
			return
		}
		var readers sync.WaitGroup
		readers.Add(2)
		stream := func(r io.Reader, prefix string) {
			defer readers.Done()
			scanner := bufio.NewScanner(r)
			scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
			for scanner.Scan() {
				line := strings.TrimSpace(scanner.Text())
				if line == "" {
					continue
				}
				appendLog(prefix + line + "\r\n")
				lower := strings.ToLower(line)
				if strings.Contains(lower, "sampling") || strings.Contains(lower, "vae") || strings.Contains(lower, "loading") || strings.Contains(lower, "%") {
					setVideoStatus(line)
				}
			}
			if err := scanner.Err(); err != nil {
				appendLog(prefix + "Ausgabe-Lesefehler: " + err.Error() + "\r\n")
			}
		}
		go stream(stdout, "[Video] ")
		go stream(stderr, "[Video-Fehler] ")
		readers.Wait()
		waitErr := cmd.Wait()
		if waitErr != nil {
			setVideoStatus("Videogenerierung fehlgeschlagen. Details stehen im Diagnoseprotokoll.")
			appendLog("FEHLER native Videogenerierung: " + waitErr.Error() + "\r\n")
			return
		}
		if !fileExists(outPath) {
			setVideoStatus("Die Videoengine wurde beendet, hat aber keine AVI-Datei erzeugt. Details stehen im Diagnoseprotokoll.")
			appendLog("FEHLER: sd-cli meldete keinen Fehler, aber die Ausgabedatei fehlt: " + outPath + "\r\n")
			return
		}
		videoStateMu.Lock()
		videoPendingOutput = outPath
		videoUIStatus = "Video erfolgreich generiert. Lade die Wiedergabe …"
		videoStateMu.Unlock()
		procPost.Call(mainHWND, wmAppVideoReady, 0, 0)
		appendLog("Video erfolgreich gespeichert: " + outPath + "\r\n")
	}()
}

func playVideoInWindow(path string) error {
	if !fileExists(path) {
		return fmt.Errorf("Video-Datei nicht gefunden: %s", path)
	}
	hwnd := controls[idVideoPreview]
	if hwnd == 0 {
		return errors.New("Video-Vorschaufenster ist nicht vorhanden.")
	}
	mfCallbackOnce.Do(func() {
		mfCallbackVTable[0] = syscall.NewCallback(mfQueryInterface)
		mfCallbackVTable[1] = syscall.NewCallback(mfAddRef)
		mfCallbackVTable[2] = syscall.NewCallback(mfRelease)
		mfCallbackVTable[3] = syscall.NewCallback(mfOnMediaPlayerEvent)
		mfCallbackObject.VTable = &mfCallbackVTable
		atomic.StoreInt32(&mfCallbackRefs, 1)
	})
	if !mfCOMInitialized {
		hr, _, _ := procCoInitializeEx.Call(0, 0x2)    // COINIT_APARTMENTTHREADED
		if int32(hr) < 0 && uint32(hr) != 0x80010106 { // RPC_E_CHANGED_MODE means COM is already initialized differently
			return fmt.Errorf("COM-Initialisierung für die Videowiedergabe fehlgeschlagen (HRESULT 0x%08X)", uint32(hr))
		}
		if uint32(hr) != 0x80010106 {
			mfCOMInitialized = true
		}
	}
	if !mfStarted {
		r, _, _ := procMFStartup.Call(0x00020070, 0)
		if int32(r) < 0 {
			return fmt.Errorf("MFStartup fehlgeschlagen (HRESULT 0x%08X)", uint32(r))
		}
		mfStarted = true
	}
	stopVideoPlayer()
	fileURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
	p, err := syscall.UTF16PtrFromString(fileURL)
	if err != nil {
		return err
	}
	var player uintptr
	hr, _, _ := procMFPCreate.Call(uintptr(unsafe.Pointer(p)), 1, 0, uintptr(unsafe.Pointer(&mfCallbackObject)), hwnd, uintptr(unsafe.Pointer(&player)))
	if int32(hr) < 0 || player == 0 {
		return fmt.Errorf("MFPCreateMediaPlayer fehlgeschlagen (HRESULT 0x%08X)", uint32(hr))
	}
	mfPlayer = player
	return nil
}

func stopVideoPlayer() {
	if mfPlayer == 0 {
		return
	}
	vtable := *(*uintptr)(unsafe.Pointer(mfPlayer))
	methods := (*[40]uintptr)(unsafe.Pointer(vtable))
	// IMFPMediaPlayer::Stop is the third method after IUnknown (vtable slot 5).
	if methods[5] != 0 {
		_, _, _ = syscall.SyscallN(methods[5], mfPlayer)
	}
	// Drop the COM reference. The media player releases its media resources.
	if methods[2] != 0 {
		_, _, _ = syscall.SyscallN(methods[2], mfPlayer)
	}
	mfPlayer = 0
}

func shutdownVideoPlayer() {
	stopVideoPlayer()
	if mfStarted {
		procMFShutdown.Call()
		mfStarted = false
	}
	if mfCOMInitialized {
		procCoUninitialize.Call()
		mfCOMInitialized = false
	}
}

func mfQueryInterface(this, riid, ppv uintptr) uintptr {
	if ppv == 0 || riid == 0 {
		return 0x80004003
	}
	requested := *(*guid)(unsafe.Pointer(riid))
	if requested == iidIUnknown || requested == iidMFPlayerCallback {
		*(*uintptr)(unsafe.Pointer(ppv)) = this
		return mfAddRef(this)
	}
	*(*uintptr)(unsafe.Pointer(ppv)) = 0
	return 0x80004002
}

func mfAddRef(this uintptr) uintptr {
	return uintptr(atomic.AddInt32(&mfCallbackRefs, 1))
}

func mfRelease(this uintptr) uintptr {
	value := atomic.AddInt32(&mfCallbackRefs, -1)
	if value < 0 {
		atomic.StoreInt32(&mfCallbackRefs, 0)
		return 0
	}
	return uintptr(value)
}

func mfOnMediaPlayerEvent(this, header uintptr) uintptr { return 0 }

func init() {
	// Restore an existing video path for the preview label. The actual player is
	// created only when the user opens the Video tab, on the UI thread.
	if lastVideoOutput != "" && fileExists(lastVideoOutput) {
		// The control does not exist until createVideoControls; set the text later.
	}
}
