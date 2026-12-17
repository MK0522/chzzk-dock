#pragma once

#include <QByteArray>
#include <functional>

class QObject;
struct obs_source;

void captureThumbnail(QObject *owner, obs_source *source, bool composed, std::function<void(QByteArray)> deliver);
