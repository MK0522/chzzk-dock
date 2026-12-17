#include "launcher.hpp"

#include <QByteArray>
#include <QCryptographicHash>
#include <QDeadlineTimer>
#include <QDir>
#include <QFileInfo>
#include <QNetworkProxy>
#include <QScopeGuard>
#include <QSaveFile>
#include <QTcpSocket>
#include <QtEndian>
#include <algorithm>
#include <windows.h>
#include <iphlpapi.h>
#include <tlhelp32.h>

namespace {
constexpr wchar_t appName[] = L"chzzk-dock.exe";
constexpr int maxLinkBytes = 4096;

// Check components before descending: neither the link nor the executable may
// traverse e.g. a directory junction to a network share.
DWORD checkLocalFile(const std::wstring &path)
{
    if (path.size() < 4 || path[0] > 127 || !iswalpha(path[0]) || path.substr(1, 2) != L":\\")
        return ERROR_INVALID_NAME;
    const auto drive = GetDriveTypeW(path.substr(0, 3).c_str());
    if (drive != DRIVE_FIXED && drive != DRIVE_REMOVABLE)
        return ERROR_BAD_DEVICE;

    size_t start = 3;
    for (;;) {
        const auto end = path.find(L'\\', start);
        const auto part = path.substr(start, end - start);
        if (part.empty() || part.back() == L'.' || part.back() == L' ' ||
            part.find_first_of(L"/:\"<>|?*") != std::wstring::npos ||
            std::any_of(part.begin(), part.end(), [](wchar_t c) { return c < 32; }))
            return ERROR_INVALID_NAME;
        const DWORD attrs = GetFileAttributesW(path.substr(0, end).c_str());
        if (attrs == INVALID_FILE_ATTRIBUTES)
            return GetLastError();
        if (attrs & (FILE_ATTRIBUTE_REPARSE_POINT | FILE_ATTRIBUTE_DEVICE))
            return ERROR_INVALID_NAME;
        if (end == std::wstring::npos)
            return (attrs & FILE_ATTRIBUTE_DIRECTORY) ? ERROR_DIRECTORY : ERROR_SUCCESS;
        start = end + 1;
    }
}

bool normalToken(HANDLE token)
{
    TOKEN_ELEVATION elevation{};
    DWORD size = 0;
    return GetTokenInformation(token, TokenElevation, &elevation, sizeof(elevation), &size) &&
           size == sizeof(elevation) && !elevation.TokenIsElevated;
}

bool sameLogon(HANDLE process)
{
    HANDLE token;
    if (!OpenProcessToken(process, TOKEN_QUERY, &token))
        return false;
    const auto close = qScopeGuard([&] { CloseHandle(token); });
    TOKEN_STATISTICS obs{}, app{};
    DWORD size;
    return normalToken(token) &&
           GetTokenInformation(GetCurrentProcessToken(), TokenStatistics, &obs, sizeof(obs), &size) &&
           GetTokenInformation(token, TokenStatistics, &app, sizeof(app), &size) &&
           obs.AuthenticationId.HighPart == app.AuthenticationId.HighPart &&
           obs.AuthenticationId.LowPart == app.AuthenticationId.LowPart;
}

enum class Instance { None, Same, Different, Unknown };

Instance processImage(HANDLE process, const std::wstring &exe, QString *differentPath = nullptr)
{
    wchar_t image[maxLinkBytes + 1];
    DWORD size = std::size(image);
    if (!QueryFullProcessImageNameW(process, 0, image, &size))
        return Instance::Unknown;
    if (CompareStringOrdinal(image, size, exe.c_str(), -1, TRUE) == CSTR_EQUAL)
        return Instance::Same;
    if (differentPath && sameLogon(process))
        *differentPath = QString::fromWCharArray(image, size);
    return Instance::Different;
}

Instance runningInstance(const std::wstring &exe, QList<quint32> *pids = nullptr, QString *differentPath = nullptr)
{
    // A mutex proves presence, not which executable owns it. Also catch a
    // same-session process starting up before it acquires the Go app's mutex.
    HANDLE mutex = OpenMutexW(SYNCHRONIZE, FALSE, L"Local\\ChzzkDock");
    if (!mutex && GetLastError() != ERROR_FILE_NOT_FOUND)
        return Instance::Unknown;
    if (mutex)
        CloseHandle(mutex);

    DWORD session;
    if (!ProcessIdToSessionId(GetCurrentProcessId(), &session))
        return Instance::Unknown;
    HANDLE snapshot = CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0);
    if (snapshot == INVALID_HANDLE_VALUE)
        return Instance::Unknown;
    const auto close = qScopeGuard([&] { CloseHandle(snapshot); });
    PROCESSENTRY32W entry{sizeof(entry)};
    if (!Process32FirstW(snapshot, &entry))
        return Instance::Unknown;

    Instance result = mutex ? Instance::Unknown : Instance::None;
    do {
        if (_wcsicmp(entry.szExeFile, appName) != 0)
            continue;
        DWORD otherSession;
        if (!ProcessIdToSessionId(entry.th32ProcessID, &otherSession))
            return Instance::Unknown;
        if (otherSession != session)
            continue;
        HANDLE process = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, FALSE, entry.th32ProcessID);
        if (!process)
            return Instance::Unknown;
        const auto image = processImage(process, exe, differentPath);
        CloseHandle(process);
        if (image != Instance::Same)
            return image;
        if (pids)
            pids->append(entry.th32ProcessID);
        result = Instance::Same;
    } while (Process32NextW(snapshot, &entry));
    return GetLastError() == ERROR_NO_MORE_FILES ? result : Instance::Unknown;
}

DWORD readLinkedApp(const QString &configPath, std::wstring &exe)
{
    const auto config = configPath.toStdWString();
    const DWORD status = checkLocalFile(config);
    if (status != ERROR_SUCCESS)
        return status;
    HANDLE file = CreateFileW(config.c_str(), GENERIC_READ, FILE_SHARE_READ, nullptr, OPEN_EXISTING,
                              FILE_FLAG_OPEN_REPARSE_POINT, nullptr);
    if (file == INVALID_HANDLE_VALUE)
        return ERROR_INVALID_DATA;
    QByteArray bytes(maxLinkBytes + 1, Qt::Uninitialized);
    DWORD read = 0;
    const BOOL ok = ReadFile(file, bytes.data(), static_cast<DWORD>(bytes.size()), &read, nullptr);
    CloseHandle(file);
    bytes.truncate(read);
    if (!ok || read > maxLinkBytes || !bytes.isValidUtf8() || bytes.startsWith("\xef\xbb\xbf"))
        return ERROR_INVALID_DATA;
    exe = QString::fromUtf8(bytes).toStdWString();
    const auto slash = exe.rfind(L'\\');
    if (slash == std::wstring::npos || _wcsicmp(exe.c_str() + slash + 1, appName) ||
        checkLocalFile(exe) != ERROR_SUCCESS)
        return ERROR_INVALID_DATA;
    return ERROR_SUCCESS;
}

// A tool window can have the same image as the app. Only the server owns
// a loopback listener. Check its accepted connection too before sending HTTP.
DockEndpoint listenerFor(const QList<quint32> &pids, quint16 clientPort = 0)
{
    const auto kind = clientPort ? TCP_TABLE_OWNER_PID_ALL : TCP_TABLE_OWNER_PID_LISTENER;
    DWORD size = 16 * 1024;
    QByteArray buffer(size, Qt::Uninitialized);
    auto status = GetExtendedTcpTable(buffer.data(), &size, FALSE, AF_INET, kind, 0);
    if (status == ERROR_INSUFFICIENT_BUFFER && size <= 16 * 1024 * 1024) {
        buffer.resize(size);
        status = GetExtendedTcpTable(buffer.data(), &size, FALSE, AF_INET, kind, 0);
    }
    if (status != NO_ERROR)
        return {};

    const auto *table = reinterpret_cast<const MIB_TCPTABLE_OWNER_PID *>(buffer.constData());
    const auto loopback = qToBigEndian<quint32>(INADDR_LOOPBACK);
    DockEndpoint listener, accepted;
    for (DWORD i = 0; i < table->dwNumEntries; ++i) {
        const auto &row = table->table[i];
        if (row.dwLocalAddr != loopback || !pids.contains(row.dwOwningPid))
            continue;
        const DockEndpoint endpoint{row.dwOwningPid, qFromBigEndian(quint16(row.dwLocalPort))};
        if (row.dwState == MIB_TCP_STATE_LISTEN) {
            if (listener.pid || endpoint.port < 1024)
                return {};
            listener = endpoint;
        } else if (row.dwState == MIB_TCP_STATE_ESTAB && row.dwRemoteAddr == loopback &&
                   qFromBigEndian(quint16(row.dwRemotePort)) == clientPort) {
            accepted = endpoint;
        }
    }
    return !clientPort || listener == accepted ? listener : DockEndpoint{};
}

enum class Probe { Ready, Connect, SocketOwner, Transport, NoReply, Response };

quint64 processBirth(HANDLE process)
{
    FILETIME start{}, exit{}, kernel{}, user{};
    if (!GetProcessTimes(process, &start, &exit, &kernel, &user))
        return 0;
    return (quint64(start.dwHighDateTime) << 32) | start.dwLowDateTime;
}

const char *probeStage(Probe result)
{
    switch (result) {
    case Probe::Ready: return "ready";
    case Probe::Connect: return "connect";
    case Probe::SocketOwner: return "socket-owner";
    case Probe::Transport: return "transport";
    case Probe::NoReply: return "no-reply";
    case Probe::Response: return "response";
    }
    return "unknown";
}

Probe ready(const DockEndpoint &endpoint, const QList<quint32> &pids)
{
    const QDeadlineTimer deadline(500);
    constexpr int limit = 4096;
    const auto port = QByteArray::number(endpoint.port);
    const QByteArray request = "GET /obs-plugin/ready HTTP/1.1\r\nHost: 127.0.0.1:" + port +
                               "\r\nX-Requested-With: ChzzkDock\r\nConnection: close\r\n\r\n";
    QByteArray reply;
    // A single empty close on Windows must not unload the editor. Never retry a received reply.
    for (int attempt = 0; attempt < 2 && !deadline.hasExpired(); ++attempt) {
        QTcpSocket socket;
        socket.setProxy(QNetworkProxy::NoProxy);
        socket.setReadBufferSize(limit);
        socket.connectToHost(QHostAddress::LocalHost, endpoint.port);
        if (!socket.waitForConnected(deadline.remainingTime()) || !socket.localPort())
            return Probe::Connect;
        if (listenerFor(pids, socket.localPort()) != endpoint)
            return Probe::SocketOwner;
        if (socket.write(request) != request.size())
            return Probe::Transport;
        while (socket.state() != QAbstractSocket::UnconnectedState) {
            if (deadline.hasExpired() || reply.size() >= limit)
                return Probe::Transport;
            if (!socket.waitForReadyRead(deadline.remainingTime()) && socket.state() != QAbstractSocket::UnconnectedState)
                return reply.isEmpty() && socket.error() == QAbstractSocket::SocketTimeoutError
                    ? Probe::NoReply : Probe::Transport;
            reply += socket.readAll();
        }
        if (!reply.isEmpty())
            break;
        if (socket.error() != QAbstractSocket::RemoteHostClosedError)
            return Probe::Transport;
    }
    if (reply.isEmpty())
        return Probe::NoReply;
    const auto body = reply.indexOf("\r\n\r\n");
    if (reply.size() >= limit || !reply.startsWith("HTTP/1.1 200 OK\r\n") || body <= 0)
        return Probe::Transport;
    const auto payload = reply.sliced(body + 4);
    if (payload == "CHZZK-DOCK/1 " + QByteArray::number(endpoint.pid) + ' ' + port + '\n')
        return Probe::Ready;
    if (!payload.startsWith("CHZZK-DOCK/1 ") || !payload.endsWith('\n'))
        return Probe::Transport;
    const auto fields = payload.trimmed().split(' ');
    bool pidOK = false, portOK = false;
    if (fields.size() == 3) {
        const auto reportedPid = fields[1].toUInt(&pidOK);
        const auto reportedPort = fields[2].toUShort(&portOK);
        if (pidOK && portOK && (reportedPid != endpoint.pid || reportedPort != endpoint.port))
            return Probe::Response;
    }
    return Probe::Transport;
}
} // namespace

bool verifiedProcessStillRunning(const DockEndpoint &endpoint)
{
    if (!endpoint.processBorn)
        return false;
    HANDLE process = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION | SYNCHRONIZE, FALSE, endpoint.pid);
    if (!process)
        return false;
    const auto close = qScopeGuard([&] { CloseHandle(process); });
    return processBirth(process) == endpoint.processBorn && WaitForSingleObject(process, 0) == WAIT_TIMEOUT;
}

DockEndpoint linkedEndpoint(const QString &configPath, AppStatus *status, const AppStatus &selection,
                            LinkCheck *check)
{
    LinkCheck local;
    auto &detail = check ? *check : local;
    if (status)
        *status = {};
    std::wstring exe;
    QList<quint32> pids;
    if (!normalToken(GetCurrentProcessToken()) || readLinkedApp(configPath, exe) != ERROR_SUCCESS)
        return {};
    detail.stage = "process-discovery";
    QString running;
    const auto instance = runningInstance(exe, &pids, &running);
    if (instance != Instance::Same) {
        if (status)
            status->canOpen = instance == Instance::None;
        if (instance != Instance::Different)
            return {};
        const auto linked = QString::fromStdWString(exe);
        if (status)
            *status = {running, linked};
        if (running.isEmpty() || running != selection.running || linked != selection.linked) {
            detail.identityMismatch = !running.isEmpty();
            return {};
        }
        // A click authorizes only the two paths the user actually saw.
        exe = running.toStdWString();
        pids.clear();
        if (checkLocalFile(exe) != ERROR_SUCCESS || runningInstance(exe, &pids) != Instance::Same)
            return {};
    } else if (!selection.running.isEmpty()) {
        return {};
    }

    detail.linkedProcessRunning = true;
    detail.stage = "listener";
    auto endpoint = listenerFor(pids);
    if (!endpoint.pid)
        return {};
    detail.stage = "process-identity";
    HANDLE process = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION | SYNCHRONIZE, FALSE, endpoint.pid);
    if (!process)
        return {};
    const auto close = qScopeGuard([&] { CloseHandle(process); });
    if (processImage(process, exe) != Instance::Same || !sameLogon(process))
        return {};
    const auto probe = ready(endpoint, pids);
    detail.stage = probeStage(probe);
    if (probe != Probe::Ready) {
        detail.identityMismatch = probe == Probe::Response;
        return {};
    }
    detail.stage = "endpoint-recheck";
    if (listenerFor(pids) != endpoint || WaitForSingleObject(process, 0) != WAIT_TIMEOUT)
        return {};
    endpoint.processBorn = processBirth(process);
    return endpoint.processBorn ? endpoint : DockEndpoint{};
}

bool saveSelectedApp(const QString &configPath, const AppStatus &selection)
{
    const auto data = selection.running.toUtf8();
    if (data.isEmpty() || data.size() > maxLinkBytes || !linkedEndpoint(configPath, nullptr, selection).port)
        return false;
    QSaveFile file(configPath);
    file.setDirectWriteFallback(false);
    std::wstring original;
    return file.open(QIODevice::WriteOnly) && file.write(data) == data.size() &&
           readLinkedApp(configPath, original) == ERROR_SUCCESS && QString::fromStdWString(original) == selection.linked &&
           file.commit();
}

QString launcherConfigFor(const QString &obsExe, const QString &moduleLauncherPath)
{
    const auto requested = QDir::toNativeSeparators(obsExe).toStdWString();
    if (checkLocalFile(requested) != ERROR_SUCCESS)
        return {};
    HANDLE file = CreateFileW(requested.c_str(), FILE_READ_ATTRIBUTES, FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE,
                              nullptr, OPEN_EXISTING, FILE_FLAG_OPEN_REPARSE_POINT, nullptr);
    if (file == INVALID_HANDLE_VALUE)
        return {};
    const auto close = qScopeGuard([&] { CloseHandle(file); });
    wchar_t resolved[maxLinkBytes + 1];
    const DWORD size = GetFinalPathNameByHandleW(file, resolved, std::size(resolved), FILE_NAME_NORMALIZED | VOLUME_NAME_DOS);
    if (size <= 4 || size >= std::size(resolved) || wmemcmp(resolved, L"\\\\?\\", 4) != 0)
        return {};
    const auto canon = QString::fromWCharArray(resolved + 4, size - 4);
    const auto suffix = QStringLiteral("\\bin\\64bit\\obs64.exe");
    if (!canon.endsWith(suffix, Qt::CaseInsensitive) || checkLocalFile(canon.toStdWString()) != ERROR_SUCCESS)
        return {};

    // OBS 33 stores the portable path as relative (GetAppConfigPath), and
    // standard/AppData config as absolute. Never use the portable filename in
    // the shared standard directory, nor accept a portable path from elsewhere.
    constexpr auto portablePath = "../../config/obs-studio/plugin_config/chzzk-dock/launcher.txt";
    const auto config = QDir::fromNativeSeparators(moduleLauncherPath);
    if (config == QLatin1StringView(portablePath)) {
        const auto expected = canon.chopped(suffix.size()) + QStringLiteral("\\config\\obs-studio\\plugin_config\\chzzk-dock\\launcher.txt");
        const auto actual = QDir::toNativeSeparators(QDir::cleanPath(QDir::current().absoluteFilePath(config)));
        return expected.compare(actual, Qt::CaseInsensitive) == 0 ? expected : QString{};
    }

    if (config.size() < 4 || config.at(1) != u':' || config.at(2) != u'/' ||
        !config.endsWith(QStringLiteral("/obs-studio/plugin_config/chzzk-dock/launcher.txt"), Qt::CaseInsensitive))
        return {};
    const auto key = QCryptographicHash::hash(canon.toUtf8(), QCryptographicHash::Sha256).toHex();
    return QDir::toNativeSeparators(QFileInfo(config).path() + QStringLiteral("/launcher-") +
                                    QString::fromLatin1(key) + QStringLiteral(".txt"));
}

QString currentOBSExecutable()
{
    wchar_t exe[maxLinkBytes + 1];
    const DWORD size = GetModuleFileNameW(nullptr, exe, std::size(exe));
    return size && size < std::size(exe) ? QString::fromWCharArray(exe, size) : QString{};
}

bool linkedAppAutoStartEnabled(const QString &configPath)
{
    // Missing marker is the legacy ON state. All other cases leave startup manual.
    const auto marker = configPath + QStringLiteral(".no-autostart");
    const auto status = checkLocalFile(marker.toStdWString());
    return status == ERROR_FILE_NOT_FOUND || status == ERROR_PATH_NOT_FOUND;
}

LaunchResult launchLinkedApp(const QString &configPath, const QString &expectedPath)
{
    const LaunchResult invalid{"invalid-link", QStringLiteral("앱 위치를 찾지 못했어요\n치지직 독 설정 → 일반에서 다시 연결하세요.")};
    std::wstring exe;
    const DWORD status = readLinkedApp(configPath, exe);
    if (status == ERROR_FILE_NOT_FOUND || status == ERROR_PATH_NOT_FOUND)
        return {"not-linked", QStringLiteral("OBS 연결 설정이 필요해요\n치지직 독 설정 → 일반에서 연결하세요.")};
    if (status != ERROR_SUCCESS || (!expectedPath.isEmpty() && QString::fromStdWString(exe) != expectedPath))
        return invalid;

    // CreateProcess inherits OBS's token. Never pass elevated rights to an
    // executable named by a user-writable file, or ask the shell to elevate.
    if (!normalToken(GetCurrentProcessToken()))
        return {"unsafe-token", QStringLiteral("OBS의 일반 권한을 확인할 수 없어 자동 실행하지 않았습니다.\n치지직 독을 직접 실행하세요.")};

    // Serialize the check and launch across OBS processes in this session.
    // Do not wait; the other launcher or the running app can do the work.
    HANDLE gate = CreateMutexW(nullptr, FALSE, L"Local\\ChzzkDock.ObsLauncher");
    if (!gate)
        return {"instance-unknown", QStringLiteral("다른 OBS에서 실행을 시도 중인지 확인할 수 없습니다.")};
    const auto closeGate = qScopeGuard([&] { CloseHandle(gate); });
    const auto wait = WaitForSingleObject(gate, 0);
    if (wait == WAIT_TIMEOUT)
        return {"launch-in-progress", QStringLiteral("다른 OBS에서 치지직 독 앱을 실행하는 중입니다.")};
    if (wait != WAIT_OBJECT_0 && wait != WAIT_ABANDONED)
        return {"instance-unknown", QStringLiteral("다른 OBS에서 실행을 시도 중인지 확인할 수 없습니다.")};
    const auto releaseGate = qScopeGuard([&] { ReleaseMutex(gate); });

    switch (runningInstance(exe)) {
    case Instance::Same:
        return {"already-running", QStringLiteral("치지직 독이 실행 중이에요")};
    case Instance::Different:
        return {"different-build", {}};
    case Instance::Unknown:
        return {"instance-unknown", QStringLiteral("실행 중인 치지직 독을 확인할 수 없습니다.\n앱을 직접 확인하세요.")};
    case Instance::None:
        break;
    }

    std::wstring command = L"\"" + exe + L"\" --obs-launch";
    const auto directory = exe.substr(0, exe.rfind(L'\\') + 1);
    STARTUPINFOW startup{sizeof(startup)};
    PROCESS_INFORMATION child{};
    if (!CreateProcessW(exe.c_str(), command.data(), nullptr, nullptr, FALSE, 0, nullptr, directory.c_str(),
                        &startup, &child))
        return {"launch-failed", QStringLiteral("앱을 자동으로 열지 못했어요\n치지직 독 앱을 직접 실행하세요.")};
    CloseHandle(child.hThread);
    CloseHandle(child.hProcess);
    return {"started", QStringLiteral("치지직 독 앱을 실행했습니다.")};
}
