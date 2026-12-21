# <img src="icon.png" width="40" alt=""> CHZZK OBS Dock

[![설치기 다운로드 (Windows 64비트)](https://img.shields.io/badge/Windows%2064bit-설치기%20다운로드-006B47?style=for-the-badge&labelColor=20242B)](https://github.com/MK0522/chzzk-dock/releases/latest/download/chzzk-dock-setup.exe)

[안정화 버전 변경 사항](https://github.com/MK0522/chzzk-dock/releases/latest) · [미리보기 포함 전체 릴리스](https://github.com/MK0522/chzzk-dock/releases)

OBS에서 치지직 방송 정보를 바꾸고 채팅과 후원을 관리하세요.

| CHZZK OBS Dock | Twitch Info Dock (비교용) |
| :---: | :---: |
| <img src="images/preview.png" width="380" alt="CHZZK OBS Dock 메인 화면의 방송 제목, 카테고리, 같이보기와 태그 설정"> | <img src="images/twitch.png" width="380" alt="Twitch Info Dock의 방송 제목, 생방송 알림, 카테고리와 태그 설정"> |

화면과 기능 설명은 미리보기 버전 `v0.8.3-beta2` 기준이며, 최신 안정화 버전과 일부 다를 수 있습니다.

---

## 주요 기능

| 기능 | 할 수 있는 일 |
| :--- | :--- |
| 방송 | 제목, 카테고리, 태그, 썸네일 바꾸기 |
| 채팅 | 채팅 모드를 바꾸고 여러 채널의 채팅을 한 창에 모아 보기 |
| 후원 | 후원 종류별로 알림 설정하기 |
| 오버레이 | 채팅창 위치를 옮기고 OBS 캡처에서 숨기기 |
| 중간 광고 | 시작 전에 알림 받고 10분 미루기 |
| 계정 | 치지직 계정을 여러 개 등록하고 전환하기 |

## 빠른 시작

1. OBS를 닫고 [설치기](https://github.com/MK0522/chzzk-dock/releases/latest/download/chzzk-dock-setup.exe)를 받아 설치하세요.
2. 치지직 독에서 **연결 설정 → OBS 플러그인 설치**를 누르세요.
3. OBS를 다시 열고 독의 **로그인 필요**를 눌러 네이버로 로그인하세요.

<details>
<summary>필요 환경과 이전 OBS 연결</summary>

- Windows 10·11(64비트), WebView2 필요. 자동 연결은 OBS Studio 33(64비트)에서 지원합니다.
- 이전 OBS는 **소스 URL → OBS 독 → 사용자 지정 브라우저 독**으로 연결하세요.
- Lua 자동 시작을 쓰던 경우, 플러그인 연결 전 OBS **도구 → 스크립트**에서 기존 치지직 독 Lua만 제거하세요.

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
