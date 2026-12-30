#include <obs-module.h>
#include <obs-frontend-api.h>
#include <util/config-file.h>

#include "browser.hpp"
#include "launcher.hpp"
#include "thumbnail.hpp"
#include <obs.hpp>
#include <QComboBox>
#include <QHBoxLayout>
#include <QMainWindow>
#include <QElapsedTimer>
#include <QMenu>
#include <QInputDialog>
#include <QStyleOptionToolButton>
#include <QStylePainter>
#include <QScrollBar>
#include <QToolButton>
#include <QMessageBox>
#include <QUuid>

#include <QCheckBox>
#include <QDockWidget>
#include <QRadioButton>
#include <QLabel>
#include <QPlainTextEdit>
#include <QProgressBar>
#include <QPushButton>
#include <QScrollArea>
#include <QVBoxLayout>
#include <QPointer>
#include <QStackedWidget>
#include <QThread>
#include <QTimer>

OBS_DECLARE_MODULE()

namespace {
class WaitingPanel final : public QScrollArea {
    Q_OBJECT
    QLabel *title = new QLabel;
    QLabel *caption = new QLabel;
    QProgressBar *pulse = new QProgressBar;
    QWidget *choices = new QWidget;
    QRadioButton *running = new QRadioButton(QStringLiteral("현재 실행 중인 앱"));
    QRadioButton *linked = new QRadioButton(QStringLiteral("OBS에 연결된 앱 · 기본"));
    QPlainTextEdit *runningPath = new QPlainTextEdit;
    QPlainTextEdit *linkedPath = new QPlainTextEdit;
    QCheckBox *rememberChoice = new QCheckBox(QStringLiteral("다음부터 이 앱으로 시작"));
    QPushButton *apply = new QPushButton;
    AppStatus shown;

    void updateChoice()
    {
        const bool useRunning = running->isChecked();
        if (!useRunning || shown.switching)
            rememberChoice->setChecked(false);
        rememberChoice->setEnabled(useRunning && !shown.switching);
        const bool dark = palette().color(QPalette::Window).lightness() < 128;
        auto style = [dark](bool selected) {
            return QStringLiteral("QPlainTextEdit { font-family: 'Segoe UI'; font-size: 12px; padding: 4px;"
                                  "border-radius: 6px; border: 1px solid %1; background: %2; color: %3; }")
                .arg(selected ? (dark ? "#45c59b" : "#087452") : (dark ? "#444956" : "#d1d6dd"),
                     dark ? "#292c35" : "#f4f6f9", dark ? "#edf0f5" : "#273140");
        };
        runningPath->setStyleSheet(style(useRunning));
        linkedPath->setStyleSheet(style(!useRunning));
        apply->setText(shown.switching ? QStringLiteral("전환 취소") :
                       useRunning ? QStringLiteral("연결") : QStringLiteral("앱 전환"));
    }

signals:
    void chosen(QString running, QString linked, bool useRunning, bool rememberChoice, bool cancel);

public:
    QPushButton *const openButton = new QPushButton(QStringLiteral("치지직 독 다시 실행"));

    WaitingPanel()
    {
        setWidgetResizable(true);
        setFrameShape(QFrame::NoFrame);
        setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
        setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Ignored);
        auto *content = new QWidget;
        auto *column = new QVBoxLayout(content);
        column->setContentsMargins(14, 14, 14, 14);
        column->setSpacing(6);
        column->addStretch();
        auto *icon = new QLabel;
        icon->setPixmap(QPixmap(QStringLiteral(":/chzzk-dock/icon.png")).scaled(46, 46, Qt::KeepAspectRatio, Qt::SmoothTransformation));
        column->addWidget(icon, 0, Qt::AlignHCenter);
        column->addSpacing(4);
        for (auto *label : {title, caption}) {
            label->setAlignment(Qt::AlignCenter);
            label->setTextFormat(Qt::PlainText);
            label->setWordWrap(true);
            label->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Preferred);
            column->addWidget(label);
        }
        caption->setStyleSheet("font-size: 13px;");
        pulse->setRange(0, 0);
        pulse->setTextVisible(false);
        pulse->setFixedSize(50, 3);
        pulse->setStyleSheet("QProgressBar { border: 0; background: #505561; } QProgressBar::chunk { background: #5ff5c0; }");
        column->addSpacing(8);
        column->addWidget(pulse, 0, Qt::AlignHCenter);
        openButton->setCursor(Qt::PointingHandCursor);
        openButton->setStyleSheet(
            "QPushButton { background: #5ff5c0; color: #10251e; font-size: 13px; font-weight: bold;"
            " border: 2px solid transparent; border-radius: 7px; padding: 6px 14px; }"
            "QPushButton:hover { background: #89ffda; } QPushButton:focus { border-color: #168b64; }"
            "QPushButton:pressed { background: #41d5a3; } QPushButton:disabled { background: #9bb5ac; }");
        column->addWidget(openButton, 0, Qt::AlignHCenter);
        auto *options = new QVBoxLayout(choices);
        options->setContentsMargins(0, 0, 0, 0);
        options->setSpacing(6);
        auto addChoice = [options](QRadioButton *radio, QPlainTextEdit *path) {
            radio->setCursor(Qt::PointingHandCursor);
            radio->setStyleSheet("font-size: 13px; font-weight: bold;");
            options->addWidget(radio);
            path->setAccessibleName(radio->text());
            path->setReadOnly(true);
            path->setWordWrapMode(QTextOption::WrapAnywhere);
            path->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
            path->setFixedHeight(58);
            path->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Fixed);
            options->addWidget(path);
        };
        addChoice(running, runningPath);
        addChoice(linked, linkedPath);
        rememberChoice->setCursor(Qt::PointingHandCursor);
        rememberChoice->setToolTip(QStringLiteral("체크하지 않으면 이번에만 연결하고 기존 기본 앱을 유지해요."));
        rememberChoice->setStyleSheet("font-size: 13px;");
        rememberChoice->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Preferred);
        options->addWidget(rememberChoice);
        apply->setCursor(Qt::PointingHandCursor);
        apply->setStyleSheet(openButton->styleSheet());
        options->addWidget(apply, 0, Qt::AlignHCenter);
        column->addWidget(choices);
        connect(running, &QRadioButton::toggled, this, [this] { updateChoice(); });
        connect(apply, &QPushButton::clicked, this, [this] {
            apply->setEnabled(false);
            emit chosen(shown.running, shown.linked, running->isChecked(), rememberChoice->isChecked(), shown.switching);
        });
        column->addStretch();
        setWidget(content);
        showState(QStringLiteral("치지직 독 연결 대기 중\n앱이 켜지면 자동으로 연결돼요."), {}, true);
    }

    void showState(const QString &message, const AppStatus &status = {}, bool waiting = false)
    {
        title->setText(message.section('\n', 0, 0));
        caption->setText(message.section('\n', 1));
        const bool dark = palette().color(QPalette::Window).lightness() < 128;
        const auto accent = waiting ? QString{} : dark ? QStringLiteral("color: #ffca78;") : QStringLiteral("color: #824700;");
        const auto style = QStringLiteral("font-size: 17px; font-weight: bold;") + accent;
        if (title->styleSheet() != style)
            title->setStyleSheet(style);
        pulse->setVisible(waiting);
        openButton->setEnabled(status.canOpen);
        openButton->setVisible(status.canOpen);
        choices->setVisible(!status.linked.isEmpty());
        if (status != shown) {
            shown = status;
            runningPath->setPlainText(status.running.isEmpty() ? QStringLiteral("확인할 수 없음") : status.running);
            linkedPath->setPlainText(status.linked);
            running->setEnabled(!status.running.isEmpty() && !status.switching);
            linked->setEnabled(!status.switching);
            (running->isEnabled() ? running : linked)->setChecked(true);
            rememberChoice->setChecked(false);
            updateChoice();
        }
        apply->setEnabled(!status.running.isEmpty());
    }
};

struct Panel {
    const char *id;
    const char *title;
    const char *route;
    QPointer<QDockWidget> dock;
    QPointer<QStackedWidget> stack;
    QPointer<WaitingPanel> notice;
    QPointer<QWidget> view;
    QPointer<QLabel> connectionNotice;
};
Panel panels[] = {{"chzzk-dock.main", "치지직 독", "/"},
                  {"chzzk-dock.mini", "치지직 미니 독", "/mini"},
                  {"chzzk-dock.stats", "치지직 통계 독", "/stats"}};

DockBrowser browser;
DockEndpoint current;
bool rechecking = false;
constexpr auto unresponsiveText = "치지직 독이 실행 중이지만 응답이 없어요";

void showConnectionNotice(const QString &text)
{
    for (auto &p : panels) {
        if (!p.connectionNotice)
            continue;
        p.connectionNotice->setText(text);
        p.connectionNotice->setVisible(!text.isEmpty());
    }
}

class ThumbnailButton final : public QToolButton {
    void paintEvent(QPaintEvent *event) override
    {
        if (!menu()) {
            QToolButton::paintEvent(event);
            return;
        }
        QStyleOptionToolButton opt;
        initStyleOption(&opt);
        const auto arrow = style()->subControlRect(QStyle::CC_ToolButton, &opt, QStyle::SC_ToolButtonMenu, this);
        const auto label = opt.text;
        opt.text.clear();
        QStylePainter painter(this);
        painter.drawComplexControl(QStyle::CC_ToolButton, opt);

        // OBS's styles can overlap the two native sub-controls. Reserve the arrow's actual area.
        auto labelRect = rect().adjusted(4, 0, -4, 0);
        if (opt.direction == Qt::LeftToRight)
            labelRect.setRight(arrow.left() - 5);
        else
            labelRect.setLeft(arrow.right() + 5);
        painter.setClipRect(labelRect);
        painter.drawItemText(labelRect, Qt::AlignCenter, opt.palette, isEnabled(), label, QPalette::ButtonText);
    }

public:
    using QToolButton::QToolButton;
    QMenu *delays = new QMenu(this);

    QSize sizeHint() const override
    {
        auto size = QToolButton::sizeHint();
        if (menu())
            size.rwidth() += 12;
        return size;
    }
};

class ThumbnailControls final : public QWidget {
    QPointer<QWidget> row;
    QPointer<QHBoxLayout> controls;
    QPointer<QVBoxLayout> edge;
    QPointer<QComboBox> scale;
    const int existingWidth;
    const int index;

    bool eventFilter(QObject *watched, QEvent *event) override
    {
        if (watched == row && event->type() == QEvent::Resize)
            QTimer::singleShot(0, this, [this] { place(); });
        return QWidget::eventFilter(watched, event);
    }

public:
    ThumbnailButton *left = new ThumbnailButton(this);
    ThumbnailButton *right = new ThumbnailButton(this);

    ThumbnailControls(QWidget *row, QHBoxLayout *controls, QVBoxLayout *edge, QComboBox *scale)
        : QWidget(row), row(row), controls(controls), edge(edge), scale(scale),
          existingWidth(controls->minimumSize().width()), index(controls->indexOf(scale) + 1)
    {
        auto *buttons = new QHBoxLayout(this);
        buttons->setContentsMargins(0, 0, 0, 0);
        buttons->setSpacing(6);
        buttons->addWidget(left);
        buttons->addWidget(right);
        setSizePolicy(QSizePolicy::Maximum, QSizePolicy::Fixed);
        row->installEventFilter(this);
    }

    void place()
    {
        if (!row || !controls || !edge || !scale)
            return;
        // A narrow Studio pane must not squeeze the zoom and scroll controls for our label.
        const bool inlineButton = row->width() >= existingWidth + sizeHint().width();
        const bool inRow = controls->indexOf(this) >= 0;
        const bool underRow = edge->indexOf(this) >= 0;
        if ((inlineButton && !inRow) || (!inlineButton && !underRow)) {
            if (inRow)
                controls->removeWidget(this);
            else if (underRow)
                edge->removeWidget(this);
            if (inlineButton)
                controls->insertWidget(index, this, 0, Qt::AlignVCenter);
            else
                edge->addWidget(this, 0, Qt::AlignLeft);
            QWidget::setTabOrder(scale, left);
            QWidget::setTabOrder(left, right);
            show();
        }
    }
};
QPointer<ThumbnailControls> thumbnailControls;
constexpr int maxThumbnailDelay = 30;

struct ThumbnailJob final : QObject {
    using QObject::QObject;
    QPointer<QWidget> view;
    DockEndpoint endpoint;
    OBSWeakSource scene;
    QElapsedTimer timer;
    QPointer<QLabel> countdown;
    QByteArray id, writer;
    int delayMs = 0;
    bool studio = false;
    bool program = false;
    bool grabbing = false;
};
QPointer<ThumbnailJob> thumbnailJob;

// Display only the dock's ticks in Qt chrome, never in the OBS graphics pipeline.
void showThumbnailTick(ThumbnailJob *job, int seconds)
{
    if (thumbnailJob != job || job->grabbing || seconds * 1000LL > job->delayMs)
        return;
    if (!job->countdown) {
        auto *main = static_cast<QMainWindow *>(obs_frontend_get_main_window());
        auto *preview = main ? main->findChild<QWidget *>(QStringLiteral("previewContainer")) : nullptr;
        auto *pane = preview;
        if (job->program) {
            auto *panes = main ? main->findChild<QHBoxLayout *>(QStringLiteral("previewLayout")) : nullptr;
            pane = panes && panes->count() ? panes->itemAt(panes->count() - 1)->widget() : nullptr;
            if (!pane || pane == preview)
                return;
        }
        auto *edge = pane ? qobject_cast<QVBoxLayout *>(pane->layout()) : nullptr;
        if (!edge || (job->program && (edge->count() != 2 || !edge->itemAt(1)->widget() ||
                                     !edge->itemAt(1)->widget()->inherits("OBSQTDisplay"))))
            return;
        auto *label = new QLabel(pane);
        label->setObjectName(QStringLiteral("chzzkThumbnailCountdown"));
        label->setAlignment(Qt::AlignCenter);
        label->setAttribute(Qt::WA_TransparentForMouseEvents);
        label->setStyleSheet(QStringLiteral("background:#123b31;color:#60ffb9;font-weight:bold;padding:3px;"));
        edge->addWidget(label);
        job->countdown = label;
    }
    job->countdown->setText(QStringLiteral("%1초 후 캡처").arg(seconds));
}

void captureNotice(const QString &message)
{
    auto *alert = new QMessageBox(QMessageBox::Information, QStringLiteral("썸네일 캡처"), message,
                                  QMessageBox::Ok, panels[0].dock);
    alert->setAttribute(Qt::WA_DeleteOnClose);
    alert->open();
}

bool thumbnailDockReady()
{
    const auto &main = panels[0];
    return !rechecking && current.port && main.dock && !main.dock->isHidden() && main.stack && main.view &&
           main.stack->currentWidget() == main.view;
}

obs_source_t *thumbnailScene(bool studio, bool program)
{
    // A request for the left Preview must never fall through to Program.
    return studio && !program ? obs_frontend_get_current_preview_scene() : obs_frontend_get_current_scene();
}

bool thumbnailSceneMatches(const ThumbnailJob *job)
{
    if (job->studio != obs_frontend_preview_program_mode_active() ||
        (!job->studio && !obs_frontend_preview_enabled()))
        return false;
    OBSSourceAutoRelease source = thumbnailScene(job->studio, job->program);
    const auto startingScene = OBSGetStrongRef(job->scene);
    return source && startingScene && static_cast<obs_source_t *>(source) == static_cast<obs_source_t *>(startingScene);
}

void finishThumbnail(const QByteArray &reason = {}, const QByteArray &jpeg = {}, bool binary = false)
{
    auto *job = thumbnailJob.data();
    if (!job)
        return;
    thumbnailJob.clear();
    delete job->countdown.data();
    if (job->view && job->endpoint == current)
        browser.thumbnail(job->view, job->endpoint.port, job->id, jpeg.isEmpty() ? ThumbnailStep::Cancel : binary ? ThumbnailStep::ImageBytes : ThumbnailStep::Image,
                          jpeg.isEmpty() ? reason : binary ? QByteArray{} : jpeg);
    job->deleteLater();
    if (thumbnailControls)
        thumbnailControls->setEnabled(!rechecking);
}

void capturePreview(bool program = false, int delay = 0)
{
    if (delay < 0 || delay > maxThumbnailDelay || thumbnailJob || !thumbnailControls || !thumbnailControls->isVisible())
        return;
    auto &main = panels[0];
    if (!thumbnailDockReady()) {
        if (main.dock)
            main.dock->show();
        captureNotice(QStringLiteral("메인 독이 연결되면 다시 캡처해 주세요."));
        return;
    }
    const bool studio = obs_frontend_preview_program_mode_active();
    if ((!studio && !obs_frontend_preview_enabled()) || (program && !studio))
        return;
    OBSSourceAutoRelease source = thumbnailScene(studio, program);
    bool hasVideo = false;
    if (auto *scene = source ? obs_scene_from_source(source) : nullptr) {
        obs_scene_enum_items(scene, [](obs_scene_t *, obs_sceneitem_t *item, void *data) {
            if (!obs_sceneitem_visible(item) || !(obs_source_get_output_flags(obs_sceneitem_get_source(item)) & OBS_SOURCE_VIDEO))
                return true;
            *static_cast<bool *>(data) = true;
            return false;
        }, &hasVideo);
    }
    if (!hasVideo) {
        captureNotice(program ? QStringLiteral("송출 장면에 표시할 영상 소스가 없어요.")
                              : QStringLiteral("미리보기 장면에 표시할 영상 소스가 없어요."));
        return;
    }

    main.dock->raise();
    auto *job = new ThumbnailJob(thumbnailControls);
    job->view = main.view;
    job->endpoint = current;
    job->scene = OBSGetWeakRef(source);
    job->id = QUuid::createUuid().toByteArray(QUuid::Id128);
    job->delayMs = delay * 1000;
    job->studio = studio;
    job->program = program;
    job->timer.start();
    thumbnailJob = job;
    thumbnailControls->setEnabled(false);
    browser.onThumbnailDecision(job->view, job, job->id, [job](int seconds) { showThumbnailTick(job, seconds); },
                                [job](bool ready, const QByteArray &writer) {
        if (thumbnailJob != job)
            return;
        if (!ready || job->endpoint != current || !thumbnailDockReady() || job->view != panels[0].view) {
            finishThumbnail();
            return;
        }
        if (job->grabbing || job->timer.elapsed() < job->delayMs)
            return;
        if (!thumbnailSceneMatches(job)) {
            finishThumbnail("scene");
            return;
        }
        job->grabbing = true;
        job->writer = writer;
        delete job->countdown.data();
        const auto source = OBSGetStrongRef(job->scene);
        captureThumbnail(job, source, !job->studio || job->program, [job](const QByteArray &jpeg) {
            if (thumbnailJob != job)
                return;
            if (!thumbnailDockReady() || job->view != panels[0].view || job->endpoint != current)
                finishThumbnail();
            else if (!thumbnailSceneMatches(job))
                finishThumbnail("scene");
            else if (!jpeg.isEmpty() && !job->writer.isEmpty()) {
                uploadDockThumbnail(job, job->endpoint, job->id, job->writer, jpeg, [job, jpeg](bool sent) {
                    if (thumbnailJob != job)
                        return;
                    if (!thumbnailDockReady() || job->view != panels[0].view || job->endpoint != current)
                        finishThumbnail();
                    else if (!thumbnailSceneMatches(job))
                        finishThumbnail("scene");
                    else
                        finishThumbnail({}, jpeg, sent);
                });
            }
            else
                finishThumbnail(jpeg.isEmpty() ? "capture" : "", jpeg);
        });
    });
    QTimer::singleShot(job->delayMs + 3500, job, [job] {
        if (thumbnailJob == job && !job->grabbing)
            finishThumbnail("timeout");
    });
    browser.thumbnail(job->view, current.port, job->id, ThumbnailStep::Countdown,
                      program ? "program" : studio ? "preview" : "current", delay);
}

void addThumbnailDelays(QMenu *menu, bool program)
{
    menu->addAction(QStringLiteral("바로 캡처"), menu, [program] { capturePreview(program, 0); });
    menu->addAction(QStringLiteral("3초 뒤"), menu, [program] { capturePreview(program, 3); });
    menu->addAction(QStringLiteral("5초 뒤"), menu, [program] { capturePreview(program, 5); });
    menu->addAction(QStringLiteral("직접 입력…"), menu, [program] {
        const bool studio = obs_frontend_preview_program_mode_active();
        bool accepted = false;
        const int delay = QInputDialog::getInt(thumbnailControls, QStringLiteral("썸네일 캡처"),
                                              QStringLiteral("대기 시간(초)"), 3, 0, maxThumbnailDelay, 1, &accepted);
        if (accepted && studio == obs_frontend_preview_program_mode_active())
            capturePreview(program, delay);
    });
}

void updateThumbnailControls()
{
    if (!thumbnailControls)
        return;
    const bool studio = obs_frontend_preview_program_mode_active();
    auto *left = thumbnailControls->left;
    auto *right = thumbnailControls->right;
    left->delays->close();
    right->delays->close();
    left->setText(studio ? QStringLiteral("미리보기 캡처") : QStringLiteral("썸네일 캡처"));
    left->setAccessibleName(left->text());
    left->setToolTip(studio ? QStringLiteral("미리보기 캡처\n화살표 또는 우클릭: 촬영 지연")
                            : QStringLiteral("현재 미리보기 캡처\n화살표 또는 우클릭: 촬영 지연"));
    left->setPopupMode(QToolButton::MenuButtonPopup);
    left->setMenu(left->delays);
    right->setVisible(studio);
    thumbnailControls->layout()->invalidate();
    thumbnailControls->place();
}

void installThumbnailButton()
{
    const auto name = QStringLiteral("chzzkDockCaptureThumbnail");
    auto *main = static_cast<QMainWindow *>(obs_frontend_get_main_window());
    auto *preview = main ? main->findChild<QWidget *>(QStringLiteral("previewContainer")) : nullptr;
    auto *row = preview ? preview->findChild<QWidget *>(QStringLiteral("previewXContainer")) : nullptr;
    auto *layout = row ? qobject_cast<QHBoxLayout *>(row->layout()) : nullptr;
    auto *edge = preview ? qobject_cast<QVBoxLayout *>(preview->layout()) : nullptr;
    auto *scale = row ? row->findChild<QComboBox *>(QStringLiteral("previewScalingMode"), Qt::FindDirectChildrenOnly) : nullptr;
    auto *bar = row ? row->findChild<QScrollBar *>(QStringLiteral("previewXScrollBar"), Qt::FindDirectChildrenOnly) : nullptr;
    const int index = layout && scale ? layout->indexOf(scale) : -1;
    // OBS has no public preview-toolbar API. Do not modify a layout we don't recognize.
    if (thumbnailControls || !layout || !edge || index < 0 || !bar || bar->orientation() != Qt::Horizontal ||
        layout->indexOf(bar) != index + 2 || !layout->itemAt(index + 1)->spacerItem() ||
        preview->findChild<QWidget *>(name))
        return;
    thumbnailControls = new ThumbnailControls(row, layout, edge, scale);
    thumbnailControls->left->setObjectName(name);
    auto *right = thumbnailControls->right;
    right->setObjectName(QStringLiteral("chzzkDockCaptureProgram"));
    right->setText(QStringLiteral("프로그램 캡처"));
    right->setAccessibleName(right->text());
    right->setToolTip(QStringLiteral("프로그램(송출 화면) 캡처\n화살표 또는 우클릭: 촬영 지연"));
    right->setPopupMode(QToolButton::MenuButtonPopup);
    right->setMenu(right->delays);
    for (auto *button : {thumbnailControls->left, right}) {
        const bool program = button == right;
        button->setToolButtonStyle(Qt::ToolButtonTextOnly);
        button->setFocusPolicy(Qt::StrongFocus);
        button->delays->setObjectName(QStringLiteral("chzzkThumbnailDelayMenu"));
        addThumbnailDelays(button->delays, program);
        button->setContextMenuPolicy(Qt::CustomContextMenu);
        QObject::connect(button, &QToolButton::customContextMenuRequested, button, [button](const QPoint &pos) {
            if (button->isEnabled())
                button->delays->popup(button->mapToGlobal(pos.x() < 0 ? QPoint(0, button->height()) : pos));
        });
        QObject::connect(button, &QToolButton::clicked, button, [program] { capturePreview(program); });
    }
    updateThumbnailControls();
    thumbnailControls->show();
}

void updatePanels(DockEndpoint endpoint, const QString &message, const AppStatus &status, bool waiting)
{
    const bool changed = current != endpoint;
    if (changed) {
        finishThumbnail();
        blog(LOG_INFO, "[chzzk-dock] %s", endpoint.port ? "connected" : "disconnected");
    }
    current = endpoint;

    const bool ready = endpoint.port && browser.ready();
    for (auto &p : panels) {
        if (!p.dock || !p.stack)
            continue;

        // A tab hidden by its neighbor isn't closed. Keep that page's edits intact.
        if (!ready || p.dock->isHidden()) {
            if (!endpoint.port)
                p.notice->showState(message, status, waiting);
            else
                p.notice->showState(ready ? QStringLiteral("치지직 독 연결 대기 중") :
                                             QStringLiteral("OBS 브라우저 대기 중\n브라우저 플러그인을 확인하세요."), {}, ready);
            if (p.stack->currentIndex() != 0) {
                p.stack->setCurrentIndex(0);
                browser.navigate(p.view, QStringLiteral("about:blank"));
            }
            continue;
        }

        if (!changed && p.stack->currentIndex() != 0)
            continue;

        p.notice->showState({}, {});
        const auto url = QStringLiteral("http://127.0.0.1:%1").arg(endpoint.port) + QString::fromLatin1(p.route);
        if (!p.view) {
            p.view = browser.create(url, p.stack);
            if (!p.view) {
                p.notice->showState(QStringLiteral("OBS 브라우저를 열지 못했어요\n다시 연결하고 있어요."));
                continue;
            }
            p.stack->addWidget(p.view);
        } else {
            browser.navigate(p.view, url);
        }
        p.stack->setCurrentWidget(p.view);
    }
}

class DockMonitor final : public QThread {
    // Used exclusively in queued callbacks on the OBS GUI thread.
    quint64 noticeVersion = 0;

public:
    QString moduleLauncherPath;

    void run() override
    {
        const auto path = launcherConfigFor(currentOBSExecutable(), moduleLauncherPath);
        auto launch = path.isEmpty()
            ? LaunchResult{"unsupported-host", QStringLiteral("지원하는 OBS 실행 경로를 확인할 수 없습니다.")}
            : linkedAppAutoStartEnabled(path) ? launchLinkedApp(path)
                                            : LaunchResult{"auto-start-off", {}};
        blog(LOG_INFO, "[chzzk-dock] launcher=%s", launch.code);

        // Only startup or an explicit user selection may launch an app.
        bool canOpen = false;
        int retry = 250;
        bool wasConnected = false;
        DockEndpoint verified, reportedUnresponsive;
        QElapsedTimer grace, recheckLog;
        bool bannerShown = false;
        bool loggedGrace = false;
        AppStatus session, pending, conflict;
        QString choiceError;
        QTimer timer;
        timer.setSingleShot(true);
        for (auto &p : panels) {
            if (!p.dock || !p.notice)
                continue;
            QObject::connect(p.dock, &QDockWidget::visibilityChanged, &timer,
                             [&timer](bool) { timer.start(75); }, Qt::QueuedConnection);
            QObject::connect(p.notice, &WaitingPanel::chosen, &timer,
                             [&](const QString &running, const QString &linked, bool useRunning, bool rememberChoice, bool cancel) {
                const AppStatus pair{running, linked};
                if (isInterruptionRequested() || running.isEmpty() || pair != conflict)
                    return;
                retry = 250;
                timer.start(0);
                choiceError.clear();
                if (cancel) {
                    pending = {};
                    return;
                }
                if (!pending.linked.isEmpty())
                    return;
                if (!useRunning) {
                    pending = pair;
                    return;
                }
                if (rememberChoice ? saveSelectedApp(path, pair) : bool(linkedEndpoint(path, nullptr, pair).port)) {
                    session = rememberChoice ? AppStatus{} : pair;
                    conflict = {};
                } else {
                    choiceError = rememberChoice ? QStringLiteral("자동 시작할 앱을 변경하지 못했어요.\n연결을 지원하는 앱인지, 저장할 수 있는지 확인하세요.")
                                           : QStringLiteral("이 앱에 연결하지 못했어요.\n앱이 연결을 지원하는지 확인한 뒤 다시 시도하세요.");
                }
            }, Qt::QueuedConnection);
            QObject::connect(p.notice->openButton, &QPushButton::clicked, &timer, [&] {
                if (!canOpen || isInterruptionRequested())
                    return;
                canOpen = false;
                launch = launchLinkedApp(path);
                blog(LOG_INFO, "[chzzk-dock] manual-launch=%s", launch.code);
                retry = 250;
                timer.start(0);
            }, Qt::QueuedConnection);
        }

        QObject::connect(&timer, &QTimer::timeout, &timer, [&] {
            constexpr int recheckWindowMs = 2800;
            constexpr int recheckIntervalMs = 220;
            AppStatus status;
            LinkCheck check;
            QElapsedTimer attempt;
            attempt.start();
            const auto endpoint = path.isEmpty() ? DockEndpoint{} : linkedEndpoint(path, &status, session, &check);
            // Only preserve the existing view; never authorize a request or a new peer on stale evidence.
            const bool uncertain = !endpoint.port && verified.port && !check.identityMismatch &&
                                   verifiedProcessStillRunning(verified);
            if (uncertain && !grace.isValid()) {
                grace.start();
                loggedGrace = !recheckLog.isValid() || recheckLog.elapsed() >= 10000;
                if (loggedGrace) {
                    recheckLog.start();
                    blog(LOG_INFO, "[chzzk-dock] recheck stage=%s probe_ms=%lld", check.stage,
                         static_cast<long long>(attempt.elapsed()));
                }
                QMetaObject::invokeMethod(this, [] {
                    rechecking = true;
                    if (thumbnailControls)
                        thumbnailControls->setEnabled(false);
                }, Qt::QueuedConnection);
            }
            if (uncertain && grace.elapsed() < recheckWindowMs) {
                if (!bannerShown && grace.elapsed() >= 500) {
                    bannerShown = true;
                    reportedUnresponsive = verified;
                    QMetaObject::invokeMethod(this, [this] {
                        ++noticeVersion;
                        showConnectionNotice(QString::fromUtf8(unresponsiveText));
                    }, Qt::QueuedConnection);
                }
                timer.start(qMin(recheckIntervalMs, int(recheckWindowMs - grace.elapsed())));
                return;
            }
            if (grace.isValid()) {
                if (loggedGrace)
                    blog(LOG_INFO, "[chzzk-dock] recheck outcome=%s stage=%s elapsed_ms=%lld",
                         endpoint.port ? (endpoint == verified ? "recovered" : "changed") : "disconnected",
                         check.stage, static_cast<long long>(grace.elapsed()));
                grace.invalidate();
            }
            const bool recoveredNotice = endpoint.port && endpoint == reportedUnresponsive;
            const bool noLongerReported = reportedUnresponsive.port &&
                (endpoint.port || check.identityMismatch || !verifiedProcessStillRunning(reportedUnresponsive));
            const bool clearNotice = bannerShown || noLongerReported || (endpoint.port && endpoint != verified);
            if (noLongerReported)
                reportedUnresponsive = {};
            bannerShown = false;
            verified = endpoint;
            if (status != session)
                session = {};
            if (status != conflict)
                choiceError.clear();
            conflict = endpoint.port ? AppStatus{} : status;
            if (!pending.linked.isEmpty() && status != pending) {
                if (status.canOpen && !isInterruptionRequested()) {
                    launch = launchLinkedApp(path, pending.linked);
                    blog(LOG_INFO, "[chzzk-dock] selected-launch=%s", launch.code);
                    status.canOpen = qstrcmp(launch.code, "launch-failed") == 0;
                    retry = 250;
                }
                pending = {};
            }
            canOpen = status.canOpen;
            bool waiting = false;
            QString message = launch.message;
            if (endpoint.port) {
                if (!wasConnected)
                    retry = 250;
                wasConnected = true;
            } else if (check.wrongLogon) {
                message = QStringLiteral("치지직 독의 실행 권한을 확인해 주세요.\n같은 Windows 계정에서 치지직 독을 일반 권한으로 다시 실행하세요.");
            } else if (canOpen && qstrcmp(launch.code, "desktop-unavailable") == 0) {
                message = launch.message;
            } else if (check.invalidLink) {
                message = QStringLiteral("연결된 앱을 찾을 수 없어요.\n치지직 독을 직접 열고 설정 → 일반에서 OBS를 다시 연결하세요.");
            } else if (canOpen) {
                message = qstrcmp(launch.code, "launch-failed") == 0
                    ? QStringLiteral("치지직 독을 열지 못했어요\n다시 시도하거나 앱을 직접 실행하세요.")
                    : !linkedAppAutoStartEnabled(path)
                        ? QStringLiteral("자동 시작이 꺼져 있어요\n치지직 독을 다시 실행하면 연결돼요.")
                        : QStringLiteral("치지직 독이 꺼져 있어요\n앱을 열면 자동으로 연결돼요.");
            } else if (!status.linked.isEmpty()) {
                status.switching = !pending.linked.isEmpty();
                message = status.switching ? QStringLiteral("실행 중인 앱을 종료해 주세요.\n트레이에서 ‘서버 종료’를 누르면 연결된 앱을 실행해요.")
                        : !choiceError.isEmpty() ? choiceError
                        : status.running.isEmpty() ? QStringLiteral("실행 중인 앱을 확인할 수 없어요.\n기존 앱을 종료하고 다시 시도하세요.")
                        : QStringLiteral("다른 치지직 독이 실행 중이에요\nOBS에 연결할 앱을 선택해 주세요.");
            } else if (!check.identityMismatch && (check.linkedProcessRunning || reportedUnresponsive.port)) {
                waiting = true;
                message = QString::fromUtf8(unresponsiveText) + QStringLiteral("\n응답이 돌아오면 자동으로 연결돼요.");
            } else if (wasConnected || qstrcmp(launch.code, "started") == 0 ||
                       qstrcmp(launch.code, "already-running") == 0 || qstrcmp(launch.code, "different-build") == 0) {
                waiting = true;
                message = wasConnected ? QStringLiteral("치지직 독 연결이 끊겼어요\n앱이 켜지면 다시 연결돼요.")
                                       : QStringLiteral("치지직 독 연결 대기 중\n앱이 켜지면 자동으로 연결돼요.");
            }

            QMetaObject::invokeMethod(this, [this, endpoint, message, status, waiting, recoveredNotice, clearNotice] {
                if (clearNotice || !endpoint.port) {
                    ++noticeVersion;
                    showConnectionNotice({});
                }
                if (rechecking && thumbnailControls && !thumbnailJob)
                    thumbnailControls->setEnabled(true);
                rechecking = false;
                updatePanels(endpoint, message, status, waiting);
                if (recoveredNotice) {
                    showConnectionNotice(QStringLiteral("다시 연결됐어요"));
                    const auto version = ++noticeVersion;
                    QTimer::singleShot(1700, this, [this, version] {
                        if (noticeVersion == version)
                            showConnectionNotice({});
                    });
                }
            }, Qt::QueuedConnection);
            if (!path.isEmpty()) {
                timer.start(pending.linked.isEmpty() ? retry : 500);
                retry = qMin(endpoint.port ? 2000 : 4000, retry * 2);
            }
        });
        timer.start(0);
        exec();
    }
};
DockMonitor *monitor = nullptr;

void stopMonitor()
{
    delete thumbnailControls.data();
    if (monitor) {
        monitor->requestInterruption();
        monitor->quit();
        monitor->wait();
        delete monitor;
        monitor = nullptr;
    }
}

void removePanels()
{
    stopMonitor();
    for (auto &p : panels) {
        if (p.view) {
            auto *view = p.view.data();
            p.view.clear();
            browser.destroy(view);
        }
    }
    browser.release();
    for (auto &p : panels) {
        if (p.dock)
            obs_frontend_remove_dock(p.id);
    }
    current = {};
}

void onEvent(obs_frontend_event event, void *)
{
    if (event == OBS_FRONTEND_EVENT_STUDIO_MODE_ENABLED || event == OBS_FRONTEND_EVENT_STUDIO_MODE_DISABLED)
        updateThumbnailControls();
    if (thumbnailJob && (event == OBS_FRONTEND_EVENT_SCENE_COLLECTION_CHANGING ||
        ((event == OBS_FRONTEND_EVENT_STUDIO_MODE_ENABLED || event == OBS_FRONTEND_EVENT_STUDIO_MODE_DISABLED ||
          event == OBS_FRONTEND_EVENT_SCENE_CHANGED || event == OBS_FRONTEND_EVENT_PREVIEW_SCENE_CHANGED) &&
         !thumbnailSceneMatches(thumbnailJob))))
        finishThumbnail("scene");
    // OBS clears scene data before EXIT. Cancel any in-flight frame first.
    if (event == OBS_FRONTEND_EVENT_SCRIPTING_SHUTDOWN) {
        delete thumbnailControls.data();
        return;
    }
    if (event == OBS_FRONTEND_EVENT_EXIT) {
        obs_frontend_remove_event_callback(onEvent, nullptr);
        removePanels();
        return;
    }
    if (event != OBS_FRONTEND_EVENT_FINISHED_LOADING || monitor)
        return;

    char *path = obs_module_config_path("launcher.txt");
    monitor = new DockMonitor;
    if (path)
        monitor->moduleLauncherPath = QString::fromUtf8(path);
    bfree(path);
    for (auto &p : panels) {
        QObject::connect(p.notice->openButton, &QPushButton::clicked, monitor, [] {
            for (auto &panel : panels)
                if (panel.notice)
                    panel.notice->openButton->setEnabled(false);
        });
    }
    monitor->start();
    installThumbnailButton();

    // OBS already restored the layout. Only ever show the main panel automatically once.
    auto *config = obs_frontend_get_user_config();
    if (config && panels[0].dock && !config_get_bool(config, "ChzzkDock", "MainDockShown")) {
        panels[0].dock->setFloating(false);
        panels[0].dock->show();
        config_set_bool(config, "ChzzkDock", "MainDockShown", true);
    }
}
} // namespace

bool obs_module_load()
{
    if ((obs_get_version() >> 24) != 33)
        return false;

    for (auto &p : panels) {
        auto *container = new QWidget;
        auto *layout = new QVBoxLayout(container);
        layout->setSpacing(0);
        layout->setContentsMargins(0, 0, 0, 0);
        auto *connectionNotice = new QLabel(container);
        connectionNotice->setObjectName(QStringLiteral("chzzkDockConnectionNotice"));
        connectionNotice->setAlignment(Qt::AlignCenter);
        connectionNotice->setWordWrap(true);
        connectionNotice->setMargin(4);
        connectionNotice->setAccessibleName(QStringLiteral("치지직 독 연결 상태"));
        connectionNotice->hide();
        layout->addWidget(connectionNotice);
        auto *stack = new QStackedWidget(container);
        layout->addWidget(stack, 1);
        auto *notice = new WaitingPanel;
        stack->addWidget(notice);
        if (!obs_frontend_add_dock_by_id(p.id, p.title, container)) {
            delete container;
            removePanels();
            return false;
        }

        p.dock = qobject_cast<QDockWidget *>(container->parentWidget());
        if (!p.dock) {
            obs_frontend_remove_dock(p.id);
            removePanels();
            return false;
        }
        p.dock->setAttribute(Qt::WA_NativeWindow);
        p.stack = stack;
        p.notice = notice;
        p.connectionNotice = connectionNotice;
    }
    obs_frontend_add_event_callback(onEvent, nullptr);
    return true;
}

void obs_module_unload()
{
    stopMonitor();
}

MODULE_EXPORT const char *obs_module_description()
{
    return "CHZZK Dock for OBS Studio";
}

#include "plugin.moc"
