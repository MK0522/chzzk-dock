#include "thumbnail.hpp"

#include <obs.hpp>
#include <graphics/vec4.h>
#include <QBuffer>
#include <QImage>
#include <QTimer>
#include <utility>

namespace {
// Split rendering, GPU download and readback across ticks as in OBS ScreenshotObj.
class FrameGrab final : public QObject {
    OBSWeakSource scene;
    const bool composed;
    std::function<void(QByteArray)> deliver;
    gs_texrender_t *target = nullptr;
    gs_stagesurf_t *surface = nullptr;
    QSize size;
    int step = 0;

    bool render()
    {
        const auto source = OBSGetStrongRef(scene);
        if (!source || obs_source_removed(source))
            return false;
        struct obs_video_info video{};
        if (composed && !obs_get_video_info(&video))
            return false;
        const int width = composed ? video.base_width : obs_source_get_width(source);
        const int height = composed ? video.base_height : obs_source_get_height(source);
        if (width < 1 || height < 1)
            return false;
        size = QSize(width, height);
        if (qMax(width, height) > 1920)
            size.scale(1920, 1920, Qt::KeepAspectRatio);
        if (size.isEmpty())
            return false;

        target = gs_texrender_create(GS_RGBA, GS_ZS_NONE);
        surface = gs_stagesurface_create(size.width(), size.height(), GS_RGBA);
        if (!surface || !gs_texrender_begin(target, size.width(), size.height()))
            return false;

        vec4 black{};
        gs_clear(GS_CLEAR_COLOR, &black, 0, 0);
        gs_projection_push();
        gs_ortho(0, float(width), 0, float(height), -100, 100);
        gs_blend_state_push();
        gs_blend_function(GS_BLEND_ONE, GS_BLEND_ZERO);
        if (composed)
            obs_render_main_texture();
        else
            obs_source_video_render(source);
        gs_blend_state_pop();
        gs_projection_pop();
        gs_texrender_end(target);
        return true;
    }

    static void tick(void *data, float)
    {
        auto *self = static_cast<FrameGrab *>(data);
        if (self->step >= 3)
            return;
        obs_enter_graphics();
        const bool finished = self->advance();
        obs_leave_graphics();
        if (finished)
            self->step = 3;
    }

    bool advance()
    {
        QImage pixels;
        switch (step++) {
        case 0:
            if (render())
                return false;
            break;
        case 1:
            gs_stage_texture(surface, gs_texrender_get_texture(target));
            return false;
        case 2:
            uint8_t *data = nullptr;
            uint32_t stride = 0;
            if (gs_stagesurface_map(surface, &data, &stride)) {
                pixels = QImage(data, size.width(), size.height(), stride, QImage::Format_RGBX8888).copy();
                gs_stagesurface_unmap(surface);
            }
            break;
        }

        QMetaObject::invokeMethod(this, [this, pixels] { finish(pixels); }, Qt::QueuedConnection);
        return true;
    }

    void finish(const QImage &pixels)
    {
        if (!deliver)
            return;
        auto send = std::exchange(deliver, {});
        QByteArray jpeg;
        QBuffer buffer(&jpeg);
        if (pixels.isNull() || obs_weak_source_expired(scene) || !buffer.open(QIODevice::WriteOnly) ||
            !pixels.save(&buffer, "JPEG", 93) || jpeg.size() > 5 * 1024 * 1024)
            jpeg.clear();
        send(jpeg);
        deleteLater();
    }

public:
    FrameGrab(QObject *owner, obs_source_t *scene, bool composed, std::function<void(QByteArray)> callback)
        : QObject(owner), scene(OBSGetWeakRef(scene)), composed(composed), deliver(std::move(callback))
    {
        QTimer::singleShot(3000, this, [this] { finish({}); });
        obs_add_tick_callback(tick, this);
    }

    ~FrameGrab() override
    {
        obs_remove_tick_callback(tick, this);
        obs_enter_graphics();
        gs_stagesurface_destroy(surface);
        gs_texrender_destroy(target);
        obs_leave_graphics();
    }
};
} // namespace

void captureThumbnail(QObject *owner, obs_source_t *source, bool composed, std::function<void(QByteArray)> deliver)
{
    new FrameGrab(owner, source, composed, std::move(deliver));
}
