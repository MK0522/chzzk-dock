//go:build windows

package core

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	TH32CS_SNAPPROCESS                = 0x00000002
	PROCESS_QUERY_LIMITED_INFORMATION = 0x1000
)

var (
	iphlpapiDLL       = syscall.NewLazyDLL("iphlpapi.dll")
	procGetOsTcpTable = iphlpapiDLL.NewProc("GetExtendedTcpTable")

	procCloseHandle                = kernel32.NewProc("CloseHandle")
	procCreateT32Snap              = kernel32.NewProc("CreateToolhelp32Snapshot")
	procProcess32FirstW            = kernel32.NewProc("Process32FirstW")
	procProcess32NextW             = kernel32.NewProc("Process32NextW")
	procOpenProcess                = kernel32.NewProc("OpenProcess")
	procQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")

	procShellExecuteW               = shell32.NewProc("ShellExecuteW")
	procSHCreateItemFromParsingName = shell32.NewProc("SHCreateItemFromParsingName")
	procSHBrowseForFolderW          = shell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromIDListW        = shell32.NewProc("SHGetPathFromIDListW")

	procCoInitializeEx      = ole32DLL.NewProc("CoInitializeEx")
	procCoUninitialize      = ole32DLL.NewProc("CoUninitialize")
	procCoCreateInstance    = ole32DLL.NewProc("CoCreateInstance")
	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	procSetWindowPos        = user32.NewProc("SetWindowPos")

	procCreateJobObjectW         = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	procGetCurrentProcess        = kernel32.NewProc("GetCurrentProcess")
	procWaitForSingleObject      = kernel32.NewProc("WaitForSingleObject")
	procGetProcessTimes          = kernel32.NewProc("GetProcessTimes")

	versionDLL                  = windows.NewLazySystemDLL("version.dll")
	procGetFileVersionInfoSizeW = versionDLL.NewProc("GetFileVersionInfoSizeW")
	procGetFileVersionInfoW     = versionDLL.NewProc("GetFileVersionInfoW")
	procVerQueryValueW          = versionDLL.NewProc("VerQueryValueW")
)

type vsFixedFileInfo struct {
	DwSignature        uint32
	DwStrucVersion     uint32
	DwFileVersionMS    uint32
	DwFileVersionLS    uint32
	DwProductVersionMS uint32
	DwProductVersionLS uint32
	DwFileFlagsMask    uint32
	DwFileFlags        uint32
	DwFileOS           uint32
	DwFileType         uint32
	DwFileSubtype      uint32
	DwFileDateMS       uint32
	DwFileDateLS       uint32
}

const (
	JobObjectExtendedLimitInformation  = 9
	JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE = 0x2000
	JOB_OBJECT_LIMIT_BREAKAWAY_OK      = 0x00000800
	CREATE_BREAKAWAY_FROM_JOB          = 0x01000000
)

type JOBOBJECT_BASIC_LIMIT_INFORMATION struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type IO_COUNTERS struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type JOBOBJECT_EXTENDED_LIMIT_INFORMATION struct {
	BasicLimitInformation JOBOBJECT_BASIC_LIMIT_INFORMATION
	IoInfo                IO_COUNTERS
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

// InitProcessJobObject는 메인 서버가 비정상 종료돼도 Windows가 자식 프로세스를 회수하도록 한다.
func InitProcessJobObject() {
	if runtime.GOOS != "windows" {
		return
	}
	hJob, _, err := procCreateJobObjectW.Call(0, 0)
	if hJob == 0 {
		LogError("[JobObject] 작업 개체 생성 실패 (CreateJobObjectW): %v", err)
		return
	}
	var info JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | JOB_OBJECT_LIMIT_BREAKAWAY_OK
	ret, _, err := procSetInformationJobObject.Call(
		hJob,
		uintptr(JobObjectExtendedLimitInformation),
		uintptr(unsafe.Pointer(&info)),
		uintptr(unsafe.Sizeof(info)),
	)
	if ret == 0 {
		LogError("[JobObject] 작업 개체 제한 설정 실패 (SetInformationJobObject): %v", err)
		procCloseHandle.Call(hJob)
		return
	}
	curProc, _, _ := procGetCurrentProcess.Call()
	ret, _, err = procAssignProcessToJobObject.Call(hJob, curProc)
	if ret != 0 {
		// 핸들을 닫지 않고 프로세스 수명 동안 유지해야 비정상 종료 시 커널이 JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE를 실행함
		LogInfo("[JobObject] 프로세스 작업 개체 등록 완료 (부모 프로세스 비정상 종료 시 자식 일괄 자동 회수 보장)")
	} else {
		LogError("[JobObject] 작업 개체 프로세스 할당 실패 (AssignProcessToJobObject): %v", err)
		procCloseHandle.Call(hJob)
	}
}

func StartParentWatchdog() {
	if runtime.GOOS != "windows" {
		return
	}
	ppid := os.Getppid()
	if ppid <= 0 {
		return
	}
	const SYNCHRONIZE = 0x00100000
	hParent, _, openErr := procOpenProcess.Call(
		uintptr(SYNCHRONIZE|PROCESS_QUERY_LIMITED_INFORMATION),
		0,
		uintptr(ppid),
	)
	if hParent == 0 {
		mode := ""
		if len(os.Args) > 1 {
			mode = os.Args[1]
		}
		message := fmt.Sprintf("OpenProcess failed: mode=%s parentPID=%d windowsError=%d (%v)", mode, ppid, openErr, openErr)
		fmt.Fprintf(os.Stderr, "[Watchdog] %s\n", message)
		LogError("[ParentWatchdog] %s", message)
		dir := filepath.Dir(getSettingsFilePath())
		if err := os.MkdirAll(dir, 0700); err == nil {
			if f, err := os.OpenFile(filepath.Join(dir, "watchdog.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
				fmt.Fprintf(f, "%s [ParentWatchdog] %s\n", time.Now().Format(time.RFC3339), message)
				f.Close()
			}
		}
		os.Exit(0)
	}

	var pCreate, pExit, pKernel, pUser uint64
	var sCreate, sExit, sKernel, sUser uint64
	curProc, _, _ := procGetCurrentProcess.Call()
	r1, _, _ := procGetProcessTimes.Call(hParent, uintptr(unsafe.Pointer(&pCreate)), uintptr(unsafe.Pointer(&pExit)), uintptr(unsafe.Pointer(&pKernel)), uintptr(unsafe.Pointer(&pUser)))
	r2, _, _ := procGetProcessTimes.Call(curProc, uintptr(unsafe.Pointer(&sCreate)), uintptr(unsafe.Pointer(&sExit)), uintptr(unsafe.Pointer(&sKernel)), uintptr(unsafe.Pointer(&sUser)))
	if r1 != 0 && r2 != 0 && pCreate > sCreate {
		procCloseHandle.Call(hParent)
		os.Exit(0)
	}

	go func() {
		procWaitForSingleObject.Call(hParent, 0xFFFFFFFF)
		procCloseHandle.Call(hParent)
		os.Exit(0)
	}()
}

// DetachFromJob: 독립적으로 실행되어야 하는 프로세스(인스톨러, 재시작 등)가 현재 Job Object에 묶여 부모 종료 시 함께 종료되지 않도록 탈출 플래그를 설정합니다.
func DetachFromJob(cmd *exec.Cmd) {
	if cmd == nil || runtime.GOOS != "windows" {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= CREATE_BREAKAWAY_FROM_JOB
}

type PROCESSENTRY32W struct {
	DwSize              uint32
	CntUsage            uint32
	Th32ProcessID       uint32
	Th32DefaultHeapID   uintptr
	Th32ModuleID        uint32
	CntThreads          uint32
	Th32ParentProcessID uint32
	PcPriClassBase      int32
	DwFlags             uint32
	SzExeFile           [260]uint16
}

type OsTcpRow struct {
	State      uint32
	LocalAddr  uint32
	LocalPort  uint32
	RemoteAddr uint32
	RemotePort uint32
	OwningPid  uint32
}

type osTcp6Row struct {
	LocalAddr     [16]byte
	LocalScopeId  uint32
	LocalPort     uint32
	RemoteAddr    [16]byte
	RemoteScopeId uint32
	RemotePort    uint32
	State         uint32
	OwningPid     uint32
}

// forEachProcess: Toolhelp32 프로세스 스냅샷을 안전하게 열고 순회하는 단일 캡슐화 헬퍼 (핸들 누수 방지 및 성능 최적화)
func forEachProcess(fn func(pid uint32, exeName string) bool) {
	hSnap, _, _ := procCreateT32Snap.Call(TH32CS_SNAPPROCESS, 0)
	if hSnap == 0 || hSnap == uintptr(syscall.InvalidHandle) {
		return
	}
	defer procCloseHandle.Call(hSnap)

	var entry PROCESSENTRY32W
	entry.DwSize = uint32(unsafe.Sizeof(entry))

	ret, _, _ := procProcess32FirstW.Call(hSnap, uintptr(unsafe.Pointer(&entry)))
	if ret == 0 {
		return
	}

	for {
		exeName := syscall.UTF16ToString(entry.SzExeFile[:])
		if !fn(entry.Th32ProcessID, exeName) {
			break
		}
		ret, _, _ = procProcess32NextW.Call(hSnap, uintptr(unsafe.Pointer(&entry)))
		if ret == 0 {
			break
		}
	}
}

func IsProcessRunning(targetExe string) bool {
	pid, _ := FindFirstProcessPID(targetExe)
	return pid != 0
}

// FindFirstProcessPID: 단일 Toolhelp32 스냅샷으로 후보 실행 파일 중 첫 번째 실행 중인 프로세스의 PID와 이름을 반환합니다.
func FindFirstProcessPID(targets ...string) (uint32, string) {
	if len(targets) == 0 {
		return 0, ""
	}
	var foundPID uint32
	var foundName string
	forEachProcess(func(pid uint32, exeName string) bool {
		for _, target := range targets {
			if strings.EqualFold(exeName, target) {
				foundPID = pid
				foundName = exeName
				return false
			}
		}
		return true
	})
	return foundPID, foundName
}

// WaitForProcessExit: SYNCHRONIZE 핸들을 열어 대상 프로세스가 종료될 때까지 커널 이벤트로 대기합니다.
// 핸들 열기에 실패하면 false를 반환해 호출자가 폴링으로 안전하게 폴백할 수 있게 합니다.
func WaitForProcessExit(pid uint32) bool {
	if runtime.GOOS != "windows" || pid == 0 {
		return false
	}
	const synchronize = 0x00100000
	const infinite = 0xFFFFFFFF
	hProc, _, _ := procOpenProcess.Call(uintptr(synchronize), 0, uintptr(pid))
	if hProc == 0 {
		return false
	}
	defer procCloseHandle.Call(hProc)

	ret, _, _ := procWaitForSingleObject.Call(hProc, uintptr(infinite))
	return ret == 0 // WAIT_OBJECT_0
}

// FindRunningObsPath: 실행 중인 obs64.exe / obs32.exe의 전체 실행 파일 경로 검색
func FindRunningObsPath() string {
	var foundPath string
	forEachProcess(func(pid uint32, exeName string) bool {
		if strings.EqualFold(exeName, "obs64.exe") || strings.EqualFold(exeName, "obs32.exe") {
			hProcess, _, _ := procOpenProcess.Call(PROCESS_QUERY_LIMITED_INFORMATION, 0, uintptr(pid))
			if hProcess != 0 {
				var buf [1024]uint16
				size := uint32(len(buf))
				qRet, _, _ := procQueryFullProcessImageNameW.Call(hProcess, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
				procCloseHandle.Call(hProcess)
				if qRet != 0 {
					foundPath = syscall.UTF16ToString(buf[:size])
					return false
				}
			}
		}
		return true
	})
	return foundPath
}

// TCP 포트 점유 확인과 대체 포트 선택

func findProcessNameByPID(targetPID uint32) string {
	if targetPID == 0 {
		return ""
	}
	var pname string
	forEachProcess(func(pid uint32, exeName string) bool {
		if pid == targetPID {
			pname = exeName
			return false
		}
		return true
	})
	return pname
}

func decodeTcpPort(rawPort uint32) int {
	return int(((rawPort & 0xFF) << 8) | ((rawPort >> 8) & 0xFF))
}

func findTcpListenerPID(port int, addressFamily uint32) uint32 {
	const tcpTableOwnerPidListener = 3
	var size uint32
	procGetOsTcpTable.Call(0, uintptr(unsafe.Pointer(&size)), 1, uintptr(addressFamily), tcpTableOwnerPidListener, 0)
	if size < 4 {
		return 0
	}

	buf := make([]byte, size)
	r1, _, _ := procGetOsTcpTable.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
		1, uintptr(addressFamily), tcpTableOwnerPidListener, 0,
	)
	if r1 != 0 {
		return 0
	}

	numEntries := int(binary.LittleEndian.Uint32(buf[0:4]))
	rowSize := int(unsafe.Sizeof(OsTcpRow{}))
	if addressFamily == 23 { // AF_INET6
		rowSize = int(unsafe.Sizeof(osTcp6Row{}))
	}

	for i := 0; i < numEntries; i++ {
		offset := 4 + (i * rowSize)
		if offset+rowSize > len(buf) {
			break
		}
		if addressFamily == 23 {
			row := (*osTcp6Row)(unsafe.Pointer(&buf[offset]))
			if decodeTcpPort(row.LocalPort) == port && row.OwningPid != 0 {
				return row.OwningPid
			}
		} else {
			row := (*OsTcpRow)(unsafe.Pointer(&buf[offset]))
			if decodeTcpPort(row.LocalPort) == port && row.OwningPid != 0 {
				return row.OwningPid
			}
		}
	}
	return 0
}

// FindListeningProcessUsingPort: IPv4/IPv6 TCP LISTEN 테이블에서 지정 포트를 점유 중인 프로세스(PID, 이름)를 반환합니다.
func FindListeningProcessUsingPort(port int) (uint32, string) {
	if port <= 0 {
		return 0, ""
	}
	for _, af := range []uint32{2 /* AF_INET */, 23 /* AF_INET6 */} {
		if pid := findTcpListenerPID(port, af); pid != 0 {
			return pid, findProcessNameByPID(pid)
		}
	}
	return 0, ""
}

// FindProcessUsingPort: 지정된 TCP 포트를 점유 중인 프로세스의 PID와 이름을 반환합니다.
func FindProcessUsingPort(port int) (uint32, string) {
	if pid, name := FindListeningProcessUsingPort(port); pid != 0 {
		return pid, name
	}
	var size uint32
	procGetOsTcpTable.Call(0, uintptr(unsafe.Pointer(&size)), 1, 2, 5, 0)
	if size == 0 {
		return 0, ""
	}

	buf := make([]byte, size)
	r1, _, _ := procGetOsTcpTable.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
		1, 2, 5, 0,
	)
	if r1 != 0 {
		return 0, ""
	}

	numEntries := binary.LittleEndian.Uint32(buf[0:4])
	rowSize := int(unsafe.Sizeof(OsTcpRow{}))

	for i := 0; i < int(numEntries); i++ {
		offset := 4 + (i * rowSize)
		if offset+rowSize > len(buf) {
			break
		}

		row := (*OsTcpRow)(unsafe.Pointer(&buf[offset]))
		if decodeTcpPort(row.LocalPort) == port && row.OwningPid != 0 {
			return row.OwningPid, findProcessNameByPID(row.OwningPid)
		}
	}
	return 0, ""
}

func ValidDockPort(port int) bool {
	return port >= 1024 && port <= 65535
}

func CheckPortAvailable(port int) (bool, uint32, string, error) {
	if !ValidDockPort(port) {
		return false, 0, "", fmt.Errorf("포트 번호는 1024 ~ 65535 사이여야 합니다 (입력값: %d)", port)
	}

	addr := fmt.Sprintf("127.0.0.1:%d", port)
	l, err := net.Listen("tcp", addr)
	if err != nil {
		pid, procName := FindProcessUsingPort(port)
		return false, pid, procName, err
	}
	_ = l.Close()
	return true, 0, "", nil
}

// FindSafeFallbackPort: IANA 사설/동적 포트 대역(49152 ~ 65535)에서 안전한 랜덤 포트 탐색 및 바인딩
func FindSafeFallbackPort() (int, net.Listener, error) {
	const minPort = 49152
	const maxPort = 65535
	const maxAttempts = 30

	for attempt := 0; attempt < maxAttempts; attempt++ {
		n, err := rand.Int(rand.Reader, big.NewInt(maxPort-minPort+1))
		if err != nil {
			continue
		}
		candidate := int(n.Int64()) + minPort
		addr := fmt.Sprintf("127.0.0.1:%d", candidate)

		listener, err := net.Listen("tcp", addr)
		if err == nil {
			return candidate, listener, nil
		}
	}

	fallbackListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, nil, fmt.Errorf("대체 포트 할당 실패: %w", err)
	}
	assignedPort := fallbackListener.Addr().(*net.TCPAddr).Port
	return assignedPort, fallbackListener, nil
}

// OBS 설치 경로와 스크립트 관리

func getExecutableMajorVersion(exePath string) int {
	if strings.TrimSpace(exePath) == "" {
		return 0
	}
	p, err := syscall.UTF16PtrFromString(exePath)
	if err != nil {
		return 0
	}
	var handle uint32
	size, _, _ := procGetFileVersionInfoSizeW.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&handle)))
	if size == 0 {
		return 0
	}
	buf := make([]byte, size)
	ret, _, _ := procGetFileVersionInfoW.Call(uintptr(unsafe.Pointer(p)), 0, size, uintptr(unsafe.Pointer(&buf[0])))
	if ret == 0 {
		LogWarn("[OBS] [%s] 버전 정보를 읽지 못해 다음 경로를 확인합니다.", ErrSysObsVersionInvalid)
		return 0
	}
	subBlock, _ := syscall.UTF16PtrFromString(`\`)
	// VerQueryValueW는 원본 버퍼 안의 주소를 돌려준다.
	defer runtime.KeepAlive(buf)
	var info *vsFixedFileInfo
	var infoLen uint32
	ret, _, _ = procVerQueryValueW.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(subBlock)),
		uintptr(unsafe.Pointer(&info)),
		uintptr(unsafe.Pointer(&infoLen)),
	)
	if ret == 0 || info == nil || infoLen < uint32(unsafe.Sizeof(*info)) || info.DwSignature != 0xFEEF04BD {
		LogWarn("[OBS] [%s] 버전 정보가 올바르지 않아 다음 경로를 확인합니다.", ErrSysObsVersionInvalid)
		return 0
	}
	return int(info.DwFileVersionMS >> 16)
}

func detectObsMajorVersionFromRoot(rootDir string) int {
	for _, rel := range [][]string{
		{"bin", "64bit", "obs64.exe"},
		{"bin", "32bit", "obs32.exe"},
		{"obs64.exe"},
		{"obs32.exe"},
	} {
		exePath := filepath.Join(append([]string{rootDir}, rel...)...)
		if major := getExecutableMajorVersion(exePath); major > 0 {
			return major
		}
	}
	return 0
}

// DetectObsScriptsDir: OBS Studio의 scripts 디렉터리를 탐색하고 실제 디스크 존재 여부를 반환합니다.
func DetectObsScriptsDir() (string, bool) {
	// 1순위: 현재 실행 중인 OBS 프로세스로부터 추론
	if runningPath := FindRunningObsPath(); runningPath != "" {
		candidate := ResolveObsScriptsDir(runningPath)
		if stat, err := os.Stat(candidate); err == nil && stat.IsDir() {
			return candidate, true
		}
	}

	// 2순위: 표준 C 드라이브 설치 경로 확인 (실행 파일 버전으로 33+ vs <33 우선 판별)
	stdRoots := []string{
		`C:\Program Files\obs-studio`,
		`C:\Program Files (x86)\obs-studio`,
	}
	for _, root := range stdRoots {
		if detectObsMajorVersionFromRoot(root) > 0 {
			candidate := resolveObsRootScriptsDir(root)
			if stat, err := os.Stat(candidate); err == nil && stat.IsDir() {
				return candidate, true
			}
		}
	}

	for _, path := range defaultObsScriptDirs {
		if stat, err := os.Stat(path); err == nil && stat.IsDir() {
			return path, true
		}
	}

	// 3순위: 디스크에 아직 존재하지 않는 경우 표준 64비트 기본 경로와 함께 false 반환
	return resolveObsRootScriptsDir(`C:\Program Files\obs-studio`), false
}

var defaultObsScriptDirs = []string{
	`C:\Program Files\obs-studio\core\frontend-tools\data\scripts`,
	`C:\Program Files\obs-studio\data\obs-plugins\frontend-tools\scripts`,
	`C:\Program Files (x86)\obs-studio\core\frontend-tools\data\scripts`,
	`C:\Program Files (x86)\obs-studio\data\obs-plugins\frontend-tools\scripts`,
}

func resolveObsRootScriptsDir(rootDir string) string {
	if major := detectObsMajorVersionFromRoot(rootDir); major > 0 {
		if major >= 33 {
			return filepath.Join(rootDir, "core", "frontend-tools", "data", "scripts")
		}
		return filepath.Join(rootDir, "data", "obs-plugins", "frontend-tools", "scripts")
	}
	for _, rel := range [][]string{
		{"core", "frontend-tools", "data", "scripts"},
		{"data", "obs-plugins", "frontend-tools", "scripts"},
		{"scripts"},
	} {
		candidate := filepath.Join(append([]string{rootDir}, rel...)...)
		if stat, err := os.Stat(candidate); err == nil && stat.IsDir() {
			return candidate
		}
	}
	return filepath.Join(rootDir, "core", "frontend-tools", "data", "scripts")
}

func cleanObsInputDir(inputPath string) string {
	cleanPath := strings.TrimSpace(inputPath)
	cleanPath = strings.Trim(cleanPath, `"'`)
	if cleanPath == "" {
		return ""
	}

	cleanPath = filepath.Clean(cleanPath)
	lowerClean := strings.ToLower(cleanPath)
	if strings.HasSuffix(lowerClean, ".lua") || strings.HasSuffix(lowerClean, ".exe") {
		cleanPath = filepath.Dir(cleanPath)
	}

	return cleanPath
}

// DeriveObsRootDir: OBS 실행 파일, 스크립트 폴더, 하위 디렉터리 경로에서 OBS 설치 루트 폴더를 추출합니다.
func DeriveObsRootDir(inputPath string) string {
	cleanPath := cleanObsInputDir(inputPath)
	norm := filepath.ToSlash(cleanPath)
	lowerNorm := strings.ToLower(norm)
	for _, marker := range []string{"/bin/64bit", "/bin/32bit", "/core/frontend-tools", "/data/obs-plugins"} {
		if idx := strings.Index(lowerNorm, marker); idx != -1 {
			return cleanPath[:idx]
		}
	}
	if strings.HasSuffix(lowerNorm, "/bin") {
		return filepath.Dir(cleanPath)
	}
	if strings.HasSuffix(lowerNorm, "/core") || strings.HasSuffix(lowerNorm, "/data") || strings.EqualFold(filepath.Base(cleanPath), "scripts") {
		parent := filepath.Dir(cleanPath)
		if st, err := os.Stat(filepath.Join(parent, "bin")); err == nil && st.IsDir() {
			return parent
		}
	}
	return cleanPath
}

// ResolveObsScriptsDir: 사용자가 입력하거나 선택한 폴더 경로로부터 scripts 디렉터리 경로를 도출합니다.
func ResolveObsScriptsDir(inputPath string) string {
	cleanPath := cleanObsInputDir(inputPath)
	if cleanPath == "" {
		def, _ := DetectObsScriptsDir()
		return def
	}
	if strings.EqualFold(filepath.Base(cleanPath), "scripts") {
		return cleanPath
	}
	return resolveObsRootScriptsDir(DeriveObsRootDir(cleanPath))
}

type winGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

type browseInfoW struct {
	hwndOwner      uintptr
	pidlRoot       uintptr
	pszDisplayName *uint16
	lpszTitle      *uint16
	ulFlags        uint32
	lpfn           uintptr
	lParam         uintptr
	iImage         int32
}

// takeCOMString은 호출자가 해제할 LPWSTR을 Go 문자열로 복사한다.
func takeCOMString(hr uintptr, ptr *uint16) (string, bool) {
	if ptr == nil {
		return "", false
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(ptr)))
	if int32(hr) < 0 {
		return "", false
	}
	return windows.UTF16PtrToString(ptr), true
}

// BrowseForObsFolder: Win32 IFileOpenDialog(폴더 선택 모드)를 사용하여 사용자에게 OBS 설치 폴더 선택 다이얼로그를 표시합니다.
func BrowseForObsFolder(title string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if title == "" {
		title = "OBS 설치 폴더(obs-studio)를 선택하세요."
	}
	titleUTF16, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return "", err
	}

	fgHwnd, _, _ := procGetForegroundWindow.Call()

	const (
		coinitApartmentThreaded = 0x2
		clsctxInprocServer      = 0x1
		fosPickFolders          = 0x00000020
		fosForceFileSystem      = 0x00000040
		fosPathMustExist        = 0x00000800
		sigdnFileSysPath        = 0x80058000
		hrCancelled             = 0x800704C7
	)

	hrInit, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
	if hrInit == 0 || hrInit == 1 {
		defer procCoUninitialize.Call()
	}

	clsidFileOpenDialog := winGUID{0xDC1C5A9C, 0xE88A, 0x4dde, [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iidIFileOpenDialog := winGUID{0xd57c7288, 0xd4ad, 0x4768, [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
	iidIShellItem := winGUID{0x43826d1e, 0xe718, 0x42ee, [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}

	var dlg **[28]uintptr
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidFileOpenDialog)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIFileOpenDialog)),
		uintptr(unsafe.Pointer(&dlg)),
	)
	if hr == 0 && dlg != nil {
		vtable := *dlg
		// IUnknown::Release (index 2)
		defer syscall.SyscallN(vtable[2], uintptr(unsafe.Pointer(dlg)))

		var opts uint32
		// IFileDialog::GetOptions (index 10) & SetOptions (index 9)
		_, _, _ = syscall.SyscallN(vtable[10], uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(&opts)))
		_, _, _ = syscall.SyscallN(vtable[9], uintptr(unsafe.Pointer(dlg)), uintptr(opts|fosPickFolders|fosForceFileSystem|fosPathMustExist))
		// IFileDialog::SetTitle (index 17)
		_, _, _ = syscall.SyscallN(vtable[17], uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(titleUTF16)))

		// 초기 폴더 설정 (C:\Program Files\obs-studio 우선, 없으면 C:\Program Files)
		for _, initDir := range []string{`C:\Program Files\obs-studio`, `C:\Program Files (x86)\obs-studio`, `C:\Program Files`} {
			if st, statErr := os.Stat(initDir); statErr == nil && st.IsDir() {
				if pInit, pErr := syscall.UTF16PtrFromString(initDir); pErr == nil {
					var folderItem **[8]uintptr
					hrItem, _, _ := procSHCreateItemFromParsingName.Call(
						uintptr(unsafe.Pointer(pInit)),
						0,
						uintptr(unsafe.Pointer(&iidIShellItem)),
						uintptr(unsafe.Pointer(&folderItem)),
					)
					if hrItem == 0 && folderItem != nil {
						// IFileDialog::SetFolder (index 12)
						_, _, _ = syscall.SyscallN(vtable[12], uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(folderItem)))
						itemVtable := *folderItem
						syscall.SyscallN(itemVtable[2], uintptr(unsafe.Pointer(folderItem)))
					}
				}
				break
			}
		}

		// IModalWindow::Show (index 3)
		hrShow, _, _ := syscall.SyscallN(vtable[3], uintptr(unsafe.Pointer(dlg)), fgHwnd)
		if uint32(hrShow) == hrCancelled {
			return "", nil
		}
		if hrShow == 0 {
			var resultItem **[8]uintptr
			// IFileDialog::GetResult (index 20)
			hrRes, _, _ := syscall.SyscallN(vtable[20], uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(&resultItem)))
			if hrRes == 0 && resultItem != nil {
				itemVtable := *resultItem
				defer syscall.SyscallN(itemVtable[2], uintptr(unsafe.Pointer(resultItem)))
				var pszPath *uint16
				// IShellItem::GetDisplayName (index 5)
				hrName, _, _ := syscall.SyscallN(itemVtable[5], uintptr(unsafe.Pointer(resultItem)), sigdnFileSysPath, uintptr(unsafe.Pointer(&pszPath)))
				if selected, ok := takeCOMString(hrName, pszPath); ok && selected != "" {
					return selected, nil
				}
			}
			return "", fmt.Errorf("선택한 폴더 경로를 읽을 수 없습니다")
		}
	}

	// 폴백: SHBrowseForFolderW
	const (
		bifReturnOnlyFSDirs = 0x00000001
		bifEditBox          = 0x00000010
		bifNewDialogStyle   = 0x00000040
	)
	displayBuf := make([]uint16, 1024)
	bi := browseInfoW{
		hwndOwner:      fgHwnd,
		pszDisplayName: &displayBuf[0],
		lpszTitle:      titleUTF16,
		ulFlags:        bifReturnOnlyFSDirs | bifEditBox | bifNewDialogStyle,
	}
	pidl, _, _ := procSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return "", nil
	}
	defer procCoTaskMemFree.Call(pidl)

	pathBuf := make([]uint16, 1024)
	ok, _, _ := procSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(&pathBuf[0])))
	if ok == 0 {
		return "", fmt.Errorf("선택한 폴더 경로를 읽을 수 없습니다")
	}
	return syscall.UTF16ToString(pathBuf), nil
}
