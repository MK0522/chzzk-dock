#include "browser.hpp"

// OBS Studio 33.0.3: obsproject/obs-browser@08a0ada1d77b7003735823ff07cf1be1fb427ac1, panel/browser-panel.hpp.
#include <browser-panel.hpp>
#include <algorithm>

DockBrowser::DockBrowser() = default;
DockBrowser::~DockBrowser() = default;

bool DockBrowser::ready()
{
    if (cef)
        return cef->initialized();

    // The panel API passes std::string across the official release DLL boundary.
    if (_ITERATOR_DEBUG_LEVEL != 0 || (obs_get_version() >> 24) != 33 || obs_browser_qcef_version() != 3)
        return false;

    // Only the already-loaded obs-browser module. With no other panels or sources,
    // OBS may not have requested CEF startup yet. Never wait on the GUI thread.
    cef.reset(obs_browser_init_panel());
    return cef && cef->init_browser();
}

QWidget *DockBrowser::create(const QString &url, QWidget *parent)
{
    if (!parent || !ready())
        return nullptr;

    // Same default browser context as OBS's Custom Browser Docks.
    return cef->create_widget(parent, url.toStdString(), nullptr);
}

void DockBrowser::navigate(QWidget *widget, const QString &url)
{
    if (widget)
        static_cast<QCefWidget *>(widget)->setURL(url.toStdString());
}

namespace {
class ThumbnailDecision final : public QObject {
    Q_OBJECT
    const QString ready;
    const QString cancel;
    const QString tickSuffix;
    const std::function<void(int)> progress;
    const std::function<void(bool, const QByteArray &)> decision;

public:
    ThumbnailDecision(QObject *owner, const QByteArray &id, std::function<void(int)> tick, std::function<void(bool, const QByteArray &)> callback)
        : QObject(owner), ready(QStringLiteral("__chzzk_thumbnail_ready:") + QString::fromLatin1(id)),
          cancel(QStringLiteral("__chzzk_thumbnail_cancel:") + QString::fromLatin1(id)),
          tickSuffix(QLatin1Char(':') + QString::fromLatin1(id)), progress(std::move(tick)), decision(std::move(callback)) {}

public slots:
    void titleChanged(const QString &title)
    {
        if (title == ready || title == cancel)
            decision(title == ready, {});
        else if (title.startsWith(ready + QLatin1Char(':'))) {
            const auto key = title.mid(ready.size() + 1).toLatin1();
            if (key.size() == 32 && std::all_of(key.cbegin(), key.cend(), [](char c) {
                    return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f');
                }))
                decision(true, key);
        } else if (title.startsWith(QStringLiteral("__chzzk_thumbnail_tick:")) && title.endsWith(tickSuffix)) {
            const int seconds = title.section(QLatin1Char(':'), 1, 1).toInt();
            if (seconds > 0)
                progress(seconds);
        }
    }
};
} // namespace

void DockBrowser::onThumbnailDecision(QWidget *widget, QObject *owner, const QByteArray &id, std::function<void(int)> tick, std::function<void(bool, const QByteArray &)> decision)
{
    // This Qt signal is visible via the panel's meta-object, not as an exported C++ symbol.
    auto *relay = new ThumbnailDecision(owner, id, std::move(tick), std::move(decision));
    QObject::connect(widget, SIGNAL(titleChanged(const QString &)), relay, SLOT(titleChanged(const QString &)));
}

void DockBrowser::thumbnail(QWidget *widget, quint16 port, const QByteArray &id, ThumbnailStep step, const QByteArray &data, int delay)
{
    // QCef executes on its main frame. Only the original local dock may consume this capture.
    QByteArray script = "if(location.href==='http://127.0.0.1:" + QByteArray::number(port) + "/'){";
    switch (step) {
    case ThumbnailStep::Countdown:
        script += "if(window.startObsThumbnailCountdown)startObsThumbnailCountdown('" + id + "','" + data + "'," + QByteArray::number(delay) + ",true" +
                  ");else window.showToast?.('썸네일 캡처','warn','치지직 독을 업데이트해 주세요.');";
        break;
    case ThumbnailStep::Cancel:
        script += "window.cancelObsThumbnailCountdown?.('" + id + "','" + data + "');";
        break;
    case ThumbnailStep::Image:
        script += "window.receiveObsThumbnail?.('" + id + "','" + data.toBase64() + "');";
        break;
    case ThumbnailStep::ImageBytes:
        script += "window.receiveObsThumbnailBinary?.('" + id + "');";
        break;
    }
    script += "}";
    static_cast<QCefWidget *>(widget)->executeJavaScript(script.toStdString());
}

void DockBrowser::destroy(QWidget *widget)
{
    // QCefWidgetInternal's destructor calls closeBrowser() synchronously.
    delete widget;
}

void DockBrowser::release()
{
    cef.reset();
}

#include "browser.moc"
