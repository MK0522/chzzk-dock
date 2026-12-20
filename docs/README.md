# <img src="icon.png" width="40" alt=""> CHZZK OBS Dock

OBS에서 치지직 방송 정보를 바꾸고 채팅과 후원을 관리하세요.

| CHZZK OBS Dock | Twitch Info Dock (비교용) |
| :---: | :---: |
| <img src="images/preview.png" width="380" alt="CHZZK OBS Dock 메인 화면의 방송 제목, 카테고리, 같이보기와 태그 설정"> | <img src="images/twitch.png" width="380" alt="Twitch Info Dock의 방송 제목, 생방송 알림, 카테고리와 태그 설정"> |

`v0.8.3-beta2` 기준

---

## ✨ 주요 기능

- **방송 설정** — 제목, 카테고리, 태그, 썸네일 변경
- **채팅과 후원** — 채팅 모드와 후원 종류별 알림 설정
- **합방 채팅** — 여러 채널의 채팅을 한 창에서 보기
- **오버레이** — 채팅 위치 조절, OBS 캡처에서 숨기기
- **중간 광고** — 시작 전 알림과 10분 미루기
- **계정 전환** — 여러 치지직 계정을 등록하고 전환

## 🚀 빠른 시작

Windows 10·11(64비트)과 Microsoft Edge WebView2 런타임을 준비하세요. 자동 연결은 공식 OBS Studio 33(64비트)에서 지원합니다.

1. OBS를 닫고 [릴리스 페이지](https://github.com/MK0522/chzzk-dock/releases)에서 `chzzk-dock-setup.exe`를 받아 설치한 뒤 앱을 실행하세요.
2. 첫 화면에서 **연결 설정 → OBS 플러그인 설치**를 누르세요.
3. OBS를 다시 열고 독 상단의 **로그인 필요**를 눌러 네이버로 로그인하세요.

<details>
<summary>연결 안내가 없거나 다른 버튼이 보이나요?</summary>

**설정 → 일반 → OBS 연결**에서 확인하세요.

- **폴더 선택**이 보이면 OBS를 설치한 `obs-studio` 폴더를 지정하세요.
- 플러그인이 이미 있으면 **연결**, 다른 앱에 연결돼 있으면 **연결 변경**을 누르세요.
- **OBS 플러그인 업데이트**가 보이면 OBS를 닫고 업데이트한 뒤 다시 여세요.
- 자동 실행은 **OBS와 함께 독 시작**에서 켜거나 끌 수 있습니다.
- 계정을 추가하려면 상단의 **채널 이름 → 새 계정 연동**을 누르세요.

</details>

<details>
<summary>이전 버전의 OBS에서 직접 연결하기</summary>

앱의 **메뉴 → 소스 URL**에서 메인 독 주소를 복사해 OBS의 **독 → 사용자 지정 브라우저 독**에 추가하세요. 방송할 때마다 앱을 직접 실행하세요.

</details>

<details>
<summary>기존 Lua 자동 시작을 사용했다면 연결 전에 확인하세요</summary>

OBS의 **도구 → 스크립트**에서 `chzzk_dock_launcher.lua`만 제거하세요. 여러 장면 모음에 등록했다면 각 모음에서 제거하고 다른 스크립트는 그대로 두세요.

</details>

[릴리스 노트](RELEASE_NOTES.md) · [Stream Deck 연동](guides/STREAM_DECK_OVERLAY_API.md) · [개발자 가이드](guides/DEVELOPER_GUIDE.md)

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
