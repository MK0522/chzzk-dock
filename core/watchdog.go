package core

import (
	"fmt"
	"os"
	"sync"
	"time"
)

var (
	// OnShutdownCallback: 워치독에 의한 자동 종료 시 자원 정리를 위한 콜백
	OnShutdownCallback func()
)

// IsObsRunning: 단일 프로세스 스냅샷으로 obs64.exe 또는 obs32.exe 실행 여부 확인
func IsObsRunning() bool {
	pid, _ := FindFirstProcessPID("obs64.exe", "obs32.exe")
	return pid != 0
}

var (
	watchdogMu         sync.RWMutex
	currentWatchdogSec int = 60
)

// GetWatchdogTimeoutSec: 현재 설정된 OBS 미실행 대기 시간(초)을 반환합니다.
func GetWatchdogTimeoutSec() int {
	watchdogMu.RLock()
	defer watchdogMu.RUnlock()
	return currentWatchdogSec
}

// SetWatchdogTimeoutSec: OBS 미실행 대기 시간(초)을 동적으로 변경합니다. (0: 즉시 종료, -1: 자동 종료 비활성화, <-1: 기본값 60초)
func SetWatchdogTimeoutSec(sec int) {
	watchdogMu.Lock()
	defer watchdogMu.Unlock()
	if sec < -1 {
		sec = 60
	}
	currentWatchdogSec = sec
}

// StartObsWatchdog: OBS 생명주기 감시 고루틴 실행
// - OBS 실행 감지 후, OBS가 종료되면 설정된 대기 시간(GetWatchdogTimeoutSec) 동안 대기 후 자동 종료 (0초: 즉시 종료)
// - -1초(사용 안 함) 설정 시 OBS가 종료되어도 자동 종료하지 않고 영구 대기
// - 대기 시간 내에 OBS가 재실행되면 카운트다운을 즉시 취소하고 연동 복구
func StartObsWatchdog(silentMode bool, obsLaunchMode bool) {
	settings := LoadSettings()
	SetWatchdogTimeoutSec(settings.WatchdogTimeoutSec)

	go func() {
		LogInfo("[Watchdog] OBS 프로세스 감시 시작 (종료 대기 유예 시간: %d초, Silent: %v, ObsLaunch: %v)", GetWatchdogTimeoutSec(), silentMode, obsLaunchMode)

		obsEverDetected := false
		var obsStoppedAt time.Time
		startTime := time.Now()

		for {
			pid, exeName := FindFirstProcessPID("obs64.exe", "obs32.exe")
			running := pid != 0

			if running {
				if !obsEverDetected {
					LogInfo("[Watchdog] OBS Studio 프로세스(%s, PID %d) 감지 완료 -> 연동 모드 활성화", exeName, pid)
					obsEverDetected = true
				}
				if !obsStoppedAt.IsZero() {
					LogInfo("[Watchdog] OBS Studio 재실행 감지 -> 자동 종료 카운트다운 취소 및 정상 모드 복구")
					obsStoppedAt = time.Time{}
				}
				if WaitForProcessExit(pid) {
					// OBS 프로세스 종료 신호를 받은 즉시 아래 종료/카운트다운 분기로 진입하기 위해 재확인
					continue
				}
				time.Sleep(2 * time.Second)
				continue
			} else {
				if obsEverDetected {
					// OBS가 실행 중이었다가 종료된 경우
					timeoutSec := GetWatchdogTimeoutSec()
					if timeoutSec < 0 {
						if obsStoppedAt.IsZero() {
							obsStoppedAt = time.Now()
							LogInfo("[Watchdog] OBS Studio 프로세스 종료 감지됨 (자동 종료 비활성화 설정으로 인해 서버 상주 유지)")
						}
					} else {
						if obsStoppedAt.IsZero() {
							obsStoppedAt = time.Now()
							if timeoutSec == 0 {
								LogInfo("[Watchdog] OBS Studio 프로세스 종료 감지! '즉시 종료' 설정으로 인해 치지직 독 서버를 즉시 자동 종료합니다.")
							} else {
								LogInfo("[Watchdog] OBS Studio 프로세스 종료 감지! 설정된 대기 시간(%d초) 카운트다운을 시작합니다.", timeoutSec)
							}
						}
						if time.Since(obsStoppedAt) >= time.Duration(timeoutSec)*time.Second {
							LogInfo("[Watchdog] OBS Studio 종료 후 대기 시간(%d초) 만료 -> 치지직 독 서버를 안전하게 자동 종료합니다.", timeoutSec)
							if GetNotifyOnShutdown() && GlobalTray != nil {
								msg := "OBS Studio 종료가 감지되어 치지직 독 서버를 자동 종료합니다."
								if timeoutSec > 0 {
									msg += fmt.Sprintf(" (%d초 만료)", timeoutSec)
								}
								GlobalTray.ShowNotification("CHZZK OBS Dock", msg)
								time.Sleep(1200 * time.Millisecond)
							}
							if OnShutdownCallback != nil {
								OnShutdownCallback()
							}
							os.Exit(0)
						}
					}
				} else if silentMode || obsLaunchMode {
					// 백그라운드 스크립트 실행 모드에서 시작 후 한 번도 OBS가 안 켜진 경우 고아 프로세스 방지
					timeoutSec := GetWatchdogTimeoutSec()
					waitLimit := time.Duration(timeoutSec) * time.Second
					if timeoutSec == 0 {
						waitLimit = 15 * time.Second
					}
					if timeoutSec >= 0 && time.Since(startTime) > waitLimit {
						LogInfo("[Watchdog] 백그라운드 대기 시간 내에 OBS Studio가 실행되지 않음 -> 서버 자동 종료")
						if GetNotifyOnShutdown() && GlobalTray != nil {
							GlobalTray.ShowNotification("CHZZK OBS Dock", "OBS Studio가 감지되지 않아 치지직 독 서버를 자동 종료합니다.")
							time.Sleep(1200 * time.Millisecond)
						}
						if OnShutdownCallback != nil {
							OnShutdownCallback()
						}
						os.Exit(0)
					}
				}
			}
			// 미감지 대기 중에는 2초, 종료 카운트다운 진행 중에는 1초 간격으로 확인
			if !obsStoppedAt.IsZero() {
				time.Sleep(1 * time.Second)
			} else {
				time.Sleep(2 * time.Second)
			}
		}
	}()
}
