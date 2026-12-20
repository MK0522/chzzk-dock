# <img src="icon.png" width="40" alt=""> CHZZK OBS Dock

OBS Studio 안에서 독을 연결하면 치지직(CHZZK) 방송 정보와 설정을 편하게 제어할 수 있는 로컬 서버 및 독 위젯 애플리케이션입니다.

스트리머들이 매번 치지직 스튜디오 웹에 접속하지 않고도 OBS 화면 안에서 방송 설정, 채팅, 후원, 오버레이를 바로 다룰 수 있도록 돕습니다.

| CHZZK OBS Dock | Twitch Info Dock (비교용) |
| :---: | :---: |
| <img src="images/preview.png" width="380" alt="CHZZK OBS Dock 메인 화면의 방송 제목, 카테고리, 같이보기와 태그 설정"> | <img src="images/twitch.png" width="380" alt="Twitch Info Dock의 방송 제목, 생방송 알림, 카테고리와 태그 설정"> |

`v0.8.2-beta1` 기준

---

## ✨ 주요 기능

- 👥 **다중 계정 전환**: 여러 치지직 계정 등록 및 빠른 전환
- 📝 **방송 정보 제어**: 방송 제목, 카테고리(즐겨찾기·추천), 태그, 같이보기, 드롭스, 썸네일, 세부 옵션(다시보기, 연령 제한, 클립, 해외 시청, 유료 프로모션)
- 🛡️ **채팅·후원 제어**: 이모티콘 전용, 슬로우 모드, 채팅/영상/미션/구독 후원 알림 설정
- 🪟 **투명 오버레이**: 클릭 통과 · 위치 수정 · 상호작용 3단 모드 전환, 다중 브라우저 소스, 모드별 커스텀 CSS, 화면 캡처 제외(`WDA_EXCLUDEFROMCAPTURE`)
- 📢 **중간 광고 HUD 알림**: 광고 예고 · 10초 전 임박 · 연기 완료 · 재생 중 알림 표시, 전역 10분 미루기 단축키 및 1회 자동 연기
- 📱 **보조 독·도구 창**: 치지직 공식 리모컨, 미니 독, OBS 방송 통계 독, 플로팅 채팅창
- 🎨 **설정과 시스템 연동**: 일반·화면·단축키·앱 정보 탭, 다크·라이트 테마 동기화, OBS 실행·종료 연동, 트레이 제어 및 인앱 업데이트

---

## 🚀 빠른 시작

### 1. 권장 사양
- **OS**: Windows 10 / 11 (64-bit) *(화면 캡처 제외 기능은 Windows 10 2004 이상)*
- **OBS Studio**: 33.x 64비트에서 플러그인으로 연결할 수 있습니다. 이전 버전은 사용자 지정 브라우저 독을 사용하세요.
- **WebView2 런타임**: 앱의 독립 창과 네이버 로그인에 필요

### 2. 설치 및 실행
1. [릴리즈 페이지](https://github.com/MK0522/chzzk-dock/releases)에서 `chzzk-dock-setup.exe`를 내려받아 설치하고 실행합니다.
2. OBS Studio 33에서 앱의 **설정 → 일반 → OBS 연결**을 열고 **연결**을 누릅니다. 필요하면 설치된 `obs-studio` 폴더를 지정하고, 연결이 끝나면 OBS를 다시 엽니다. 이후 **OBS와 함께 독 시작**을 따로 끄거나 켤 수 있습니다.
3. 메인 독 상단의 계정 메뉴에서 **새 계정 연동**을 선택해 로그인합니다.
4. 이전 OBS 버전에서는 앱 메뉴의 **소스 URL**에서 주소를 복사해 OBS의 **독 → 사용자 지정 브라우저 독**에 추가합니다. 이 경우 앱은 직접 실행합니다.

이전 버전의 Lua 자동 시작을 사용했다면 연결하기 전에 OBS의 **도구 → 스크립트**에서 `chzzk_dock_launcher.lua`만 제거하세요. 여러 장면 모음에 등록한 경우 해당 모음마다 제거합니다. 다른 스크립트는 그대로 둡니다.

---

## 프론트엔드와 백엔드의 역할

- **프론트엔드:** 받은 데이터를 화면에 그리고 사용자 입력을 전달한다. 줄바꿈, 스크롤, 포인터·키보드 입력, 애니메이션, 실제 화면에서 보이는 범위 판정처럼 UI 상태나 DOM에 의존하는 가벼운 처리는 화면에서 맡는다.
- **Go 백엔드:** 외부 HTTP API·소켓 연결, 인증, 재연결, 데이터 검증·정규화·보관, 정렬·중복 제거·만료·페이지 계산 등 데이터와 업무 규칙을 맡는다. 표시용 상태와 변경분은 계산을 마친 뒤 프론트에 전달한다.
- **중복 계산 금지:** 백엔드를 거쳐 오는 데이터에 이미 적용한 정렬·집계·필터·표시용 색 계산을 프론트에서 다시 수행하지 않는다. 화면 자체에 의존하는 간단한 계산만 프론트에 남긴다.
- **합방 채팅 수집:** 치지직 공식 개발자 API는 사용하지 않는다. 일반 공개 방송의 같은 계정 세대·채널은 Go 시청자용 수신기를 공유하며, 창별 표시 상태는 분리한다. 일시 단절은 기존 표시를 유지하며 Go 연결을 먼저 재시도한다. 확인 가능한 재수신 중복만 거르고, 권한과 연결 상태는 Go에서 처리하며, 별도의 수집용 WebView로 대체하지 않는다.
- **브라우저 기반 수집 예외:** 정식 데이터 인터페이스로 필요한 데이터와 권한을 확보할 수 있으면 Go에서 직접 수집한다. 화면에서만 읽을 수 있는 값은 수집용 JS가 필요한 정보만 추출해 Go에 전달한다. 수집 코드는 표시 UI와 분리하고, 같은 권한과 채널 범위의 수집은 가능한 한 공유한다.

---

## 개선 이력

합방 채팅은 창을 준비하면서 이미 아는 채널에 연결합니다. 과거 기록이 늦어도 실시간 채팅을 계속 받고, 파티원 변경 시에는 기존 채팅과 스크롤을 유지하면서 변경된 채널만 반영합니다. 공개 배포 이력은 [릴리스 노트](RELEASE_NOTES.md)에서 볼 수 있습니다.

[Stream Deck 오버레이 연동 가이드](guides/STREAM_DECK_OVERLAY_API.md)

---

## 📁 프로젝트 구조

```text
chzzk-dock/
├── core/                         # 백엔드 핵심 로직 및 Windows 창·트레이 제어
│   ├── app/                      # 앱 시작·종료, HTTP 서버, 방송·후원·합방·Stream Deck 연동
│   │   ├── startup.go            # 트레이, 단일 인스턴스, 서버 수명 관리
│   │   ├── resources.go          # 임베디드 UI, 아이콘, 버전 정보 읽기
│   │   ├── routes.go             # HTTP 라우팅과 UI 응답
│   │   └── chzzkdock_handlers.go # 방송·채팅·후원·리모컨 API 처리
│   ├── auth_webview.go           # 네이버 로그인 WebView2 팝업 인증
│   ├── chat_overlay.go, .js      # 투명 오버레이 창 모드 전환, 전역 단축키 및 드래그/스타일 주입
│   ├── credentials.go            # Windows 자격 증명 관리자 기반 다중 계정 저장
│   ├── dock_manager.go           # 프리셋, 즐겨찾기, 앱 설정 저장 및 업데이트 확인
│   ├── errors.go                 # 도메인별 에러 코드 정의
│   ├── logger.go                 # 메모리 링 버퍼 기반 로그 기록 및 열람
│   ├── obs_profile.go            # OBS 방송·녹화 프로필 설정 조회
│   ├── obs_ws_diag.go            # OBS WebSocket 설정 조회 및 연결 진단
│   ├── overlay_layers.go         # 오버레이 소스 목록 저장 및 실행/배치 관리
│   ├── overlay_window.go         # 멀티 모니터 위치 복원, 전역 단축키, 리사이즈·자르기 계산
│   ├── process.go                # OBS 프로세스 감지 및 기동 상태 확인
│   ├── security.go               # 로컬 Host 검증, 요청 인증 헤더 및 GET 캐시
│   ├── sysinfo.go                # 시스템 사양 수집 및 진단 리포트 생성
│   ├── tray.go                   # Windows 시스템 트레이 아이콘 및 메뉴
│   ├── user_webview.go           # 메인 독·채팅·리모컨·오버레이 WebView2 창 관리
│   └── watchdog.go               # OBS 종료 감시 및 자동 종료 타이머
├── docs/                         # 공개 문서 및 이미지
│   ├── guides/                   # 외부 연동 가이드
│   ├── images/                   # 미리보기와 사용 안내 이미지
│   ├── icon.png                  # 앱에 포함되는 아이콘
│   ├── licenses/                 # 오픈소스 라이선스 전문
│   ├── README.md                 # 프로젝트 안내 문서
│   └── RELEASE_NOTES.md          # 최신 릴리스 노트
├── obs-plugin/                   # OBS 33 네이티브 플러그인 및 Go 임베드
├── scripts/                      # 빌드·자동화 스크립트
│   ├── bump_version.ps1          # 버전 문자열 일괄 갱신 스크립트
│   ├── chzzk_dock_launcher.lua   # 구버전 Lua 자동 시작 스크립트 (새 배포에는 포함하지 않음)
│   └── prepare_release_notes.ps1 # 릴리즈 노트 제목/본문 분리 스크립트
├── ui/                           # 웹 프론트엔드 UI
│   ├── ad-hud/                   # 중간 광고 알림 HUD 오버레이 페이지
│   ├── main-dock/                # 메인 방송 제어 및 설정 독 UI
│   ├── mini-dock/                # 미니 컨트롤러 독 UI
│   ├── overlay-settings/         # 오버레이 소스·모드 관리 UI
│   ├── shared/                   # 공통 API 클라이언트, 유틸리티 및 테마 CSS
│   └── stats-dock/               # OBS 방송/녹화 통계 독 UI
├── app.manifest                  # Windows DPI 및 실행 매니페스트
├── build.bat                     # 실행 파일 빌드 스크립트
├── go.mod, go.sum                # Go 모듈 및 의존성 정의
├── icon.ico                      # Windows 실행 파일 아이콘
├── installer.iss                 # Inno Setup 설치 파일 생성 스크립트
├── LICENSE                       # 프로젝트 라이선스 (MPL-2.0)
├── main.go                       # 실행 진입점과 리소스 임베드
├── resource_windows_amd64.syso   # Windows 실행 파일 리소스
├── tailwind.config.js            # Tailwind CSS 설정
└── versioninfo.json              # 실행 파일 버전 및 메타데이터
```

---

## 🛠️ 개발자 빌드 가이드

프로젝트 루트에서 `go test -short ./...`로 일반 테스트를 실행합니다. Windows 데스크톱에서 WebView2, Chrome 또는 Edge, Node.js를 준비한 뒤 `go test ./...`로 브라우저와 창 동작까지 확인할 수 있습니다. 오버레이 재사용 검증도 실행하려면 PowerShell에서 `$env:CHZZK_OVERLAY_INTEGRATION = "1"`을 먼저 설정합니다.

`go.mod`의 도구 체인 설정(`go1.27.4`)을 적용한 Windows 환경에서 `build.bat`을 실행하거나 아래 명령어로 직접 빌드합니다.

```powershell
# 1. PE 리소스 생성 (아이콘, 매니페스트, 메타데이터 번들링)
go run github.com/josephspurrier/goversioninfo/cmd/goversioninfo@v1.7.0 -64 -o resource_windows_amd64.syso

# 2. 단일 바이너리 빌드 (콘솔 창 숨김, 심볼 및 로컬 경로 제거)
go build -trimpath -ldflags="-H windowsgui -s -w" -o chzzk-dock.exe .
```

위 기본 빌드에는 OBS 플러그인이 포함되지 않습니다. 플러그인 포함 빌드에서는 네이티브 Release DLL을 `obs-plugin/build/plugin/Release/chzzk-dock.dll`에 만든 뒤 Go 빌드에 `-tags obsplugin`을 추가합니다.

---

## ⚠️ 면책 조항 (Disclaimer)

본 소프트웨어는 네이버(치지직)의 공식 배포 서비스가 아니며, 개인 방송 환경의 편의를 위해 제작된 독립 오픈소스 도구입니다. 본 프로그램 사용으로 인해 발생하는 모든 책임은 사용자 본인에게 있습니다.

> **🔐 인증 정보 보호 안내**  
> 쿠키 정보(`NID_AUT`, `NID_SES`)는 평문 파일에 저장되지 않으며, Windows 자격 증명 관리자에 암호화 보관되어 필요 시 치지직 API 통신에만 사용됩니다.

---

## 📜 라이선스 (License)

- **CHZZK OBS Dock**: 본 프로젝트는 [Mozilla Public License 2.0 (MPL-2.0)](../LICENSE) 라이선스 하에 배포됩니다.
- **오픈소스 크레딧 (Third-party Licenses)**: 본 프로젝트에서 사용하는 써드파티 오픈소스 목록입니다. 각 라이선스 전문은 링크된 문서를 통해 확인하실 수 있습니다.
  - [wailsapp/go-webview2](https://github.com/wailsapp/go-webview2) — [MIT License](licenses/MIT.md) (Copyright © 2021 Lea Anthony)
  - [golang.org/x/sys](https://github.com/golang/sys) — [BSD-3-Clause License](licenses/BSD-3-Clause.md) (Copyright © 2009 The Go Authors)
  - [jchv/go-winloader](https://github.com/jchv/go-winloader) — [MIT License](licenses/MIT.md) (Copyright © 2021 John Chadwick)
  - [Tailwind CSS](https://tailwindcss.com/) — [MIT License](licenses/MIT.md) (Copyright © Tailwind Labs, Inc.)
  - [Lucide Icons](https://lucide.dev/) — [ISC License](licenses/ISC.md) (Copyright © Lucide Contributors 2022)

---

> 🤖 **안내**: 본 프로젝트와 `README.md` 문서는 AI를 활용해 작성되었습니다.
