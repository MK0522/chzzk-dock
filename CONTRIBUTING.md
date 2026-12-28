# 치지직 독 기여 안내

- 설치·사용법: [README](https://github.com/MK0522/chzzk-dock#readme)
- 버그·기능 제안: [Issues](https://github.com/MK0522/chzzk-dock/issues)
- 보안 취약점: [비공개 제보](https://github.com/MK0522/chzzk-dock/security/advisories/new) (공개 이슈 등록 금지)

## 이슈 작성

**버그 제보**
- 제목: 화면명 + 증상
- 환경: 앱 버전, 설치형/포터블, Windows, OBS 버전·연결 방식
- 재현 순서: 조작 경로 및 순서
- 결과: 기대 동작 vs 실제 동작, 재현 빈도

**기능 제안**
- 불편한 작업
- 현재 해결 방법
- 기대 동작

**보안 제보**
- 대상: 로그인 정보 노출, 비의도 방송 설정 변경, 설치·업데이트 권한 문제
- 포함 정보: 버전, 재현 조건, 예상 영향 (쿠키·스트림 키·개인 주소 마스킹)

## 로컬 개발

기준 환경: Windows x64, Go 1.27.5, Node.js 26 LTS, WebView2(Windows 11 기본 포함)

```powershell
# 빌드 확인
go build ./...

# Go 테스트 (브라우저 통합 테스트 제외)
go test -short -count=1 ./...

# 정적 검사 (CI 동일: golangci-lint v2.16.0)
golangci-lint run

# JS 테스트
node --test scripts/obs-dock-restart.test.cjs scripts/overlay-chat.test.cjs scripts/remote-diagnostics.test.cjs scripts/ui-regression.test.cjs scripts/ui-sync.test.cjs
```

**개발용 실행 파일 (OBS 플러그인 DLL 미포함)**
```powershell
go run github.com/josephspurrier/goversioninfo/cmd/goversioninfo@v1.7.0 -64 -o resource_windows_amd64.syso packaging/versioninfo.json
go build -o chzzk-dock.exe .
```

**OBS 플러그인 포함 빌드**
- [릴리스 워크플로](https://github.com/MK0522/chzzk-dock/blob/main/.github/workflows/release.yml) 절차에 따라 Visual Studio 2026(x64 C++) + CMake로 `chzzk-dock.dll` 빌드
- `obs-plugin/build/plugin/Release/chzzk-dock.dll` 배치 후 `.\build.bat` 실행
- 설치형 생성 시 Inno Setup 6 필요

## 디렉터리 구조

- `main.go` — 진입점, UI 리소스 임베드
- `internal/app/` — 시작·종료, HTTP 라우팅, 요청 핸들러
- `internal/core/` — 인증, 외부 통신, 설정 저장, Windows 연동
- `internal/{party,obs,updater,streamdeck}/` — 파티·OBS·업데이트·Stream Deck 도메인
- `internal/testenv/` — 테스트 격리 실행 환경
- `tests/e2e/` — 브라우저 E2E 테스트 (`-tags e2e`)
- `ui/` — 화면별 HTML·CSS·JS, 공용 코드(`shared/`)
- `obs-plugin/` — OBS 네이티브 플러그인
- `packaging/`, `scripts/` — 설치·버전 리소스, 빌드 자동화

## 커밋 및 PR

- `main`에서 브랜치 분기, PR당 한 가지 목적
- 커밋 제목: `fix(chat): 채팅창 재연결 시 중복 표시 방지` (type/scope 영문, 설명 한국어)
- 커밋 본문: 변경 이유, 영향 범위
- 테스트: 대상 코드 옆 배치, 임시 설정·모의 계정 사용 (실제 계정·OBS 폴더 변경 금지)

**PR 체크 항목**
- 변경 이유 및 사용자 체감 차이
- 실행한 명령·결과 및 미검증 환경
- UI 변경 시 전후 캡처 (개인 정보 마스킹)
- 로그인, 저장 위치, 외부 통신, 관리자 권한 변경 여부
