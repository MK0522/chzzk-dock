#pragma once

#include <functional>
#include <memory>
#include <QByteArray>

struct QCef;
class QObject;
class QString;
class QWidget;

enum class ThumbnailStep { Countdown, Cancel, Image, ImageBytes };

// GUI thread only, from FINISHED_LOADING until EXIT.
class DockBrowser final {
public:
    DockBrowser();
    ~DockBrowser();

    bool ready();
    QWidget *create(const QString &url, QWidget *parent);
    void navigate(QWidget *widget, const QString &url);
    void onThumbnailDecision(QWidget *widget, QObject *owner, const QByteArray &id, std::function<void(int)> tick, std::function<void(bool, const QByteArray &)> decision);
    void thumbnail(QWidget *widget, quint16 port, const QByteArray &id, ThumbnailStep step, const QByteArray &data = {}, int delay = 0);
    void destroy(QWidget *widget);
    void release();

private:
    std::unique_ptr<QCef> cef;
};
