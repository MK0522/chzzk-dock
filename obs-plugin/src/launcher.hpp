#pragma once

#include <QString>
#include <functional>

class QObject;

struct LaunchResult {
    const char *code;
    QString message;
};

QString currentOBSExecutable();
QString launcherConfigFor(const QString &obsExe, const QString &moduleLauncherPath);
bool linkedAppAutoStartEnabled(const QString &configPath);
LaunchResult launchLinkedApp(const QString &configPath, const QString &expectedPath = {});

struct DockEndpoint {
    quint32 pid = 0;
    quint16 port = 0;
    quint64 processBorn = 0;
    bool operator==(const DockEndpoint &) const = default;
};

struct AppStatus {
    QString running;
    QString linked;
    bool canOpen = false;
    bool switching = false;
    bool operator==(const AppStatus &) const = default;
};

struct LinkCheck {
    const char *stage = "link";
    bool invalidLink = false;
    bool wrongLogon = false;
    bool identityMismatch = false;
    bool linkedProcessRunning = false;
};

bool verifiedProcessStillRunning(const DockEndpoint &endpoint);
void uploadDockThumbnail(QObject *owner, const DockEndpoint &endpoint, const QByteArray &id, const QByteArray &key,
                         const QByteArray &jpeg, std::function<void(bool)> completion);
DockEndpoint linkedEndpoint(const QString &configPath, AppStatus *status = nullptr,
                            const AppStatus &selection = {}, LinkCheck *check = nullptr);
bool saveSelectedApp(const QString &configPath, const AppStatus &selection);
