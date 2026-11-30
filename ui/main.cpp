#include <QGuiApplication>
#include <QQuickView>
#include <QQmlContext>
#include <QQmlEngine>
#include <QUrl>

#include "ipc_bridge.h"

int main(int argc, char *argv[])
{
    QCoreApplication::setAttribute(Qt::AA_EnableHighDpiScaling);
    QGuiApplication app(argc, argv);
    app.setApplicationName(QStringLiteral("whatsut.stanislawtlolka.whatsut"));
    app.setOrganizationName(QStringLiteral("whatsut.stanislawtlolka.whatsut"));

    IpcBridge bridge;

    QQuickView view;
    view.setTitle(QStringLiteral("WhatsUT"));
    view.setResizeMode(QQuickView::SizeRootObjectToView);
    view.rootContext()->setContextProperty(QStringLiteral("WhatsutBridge"), &bridge);
    view.setSource(QUrl(QStringLiteral("qrc:/qml/Main.qml")));

    if (view.status() == QQuickView::Error) {
        return 1;
    }

    bridge.connectToDaemon();
    view.show();
    return app.exec();
}
