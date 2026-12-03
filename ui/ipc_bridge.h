#pragma once

#include <QObject>
#include <QLocalSocket>
#include <QTimer>
#include <QVariant>
#include <QVariantMap>

class IpcBridge : public QObject
{
    Q_OBJECT
    Q_PROPERTY(bool daemonConnected READ daemonConnected NOTIFY daemonConnectedChanged)
    Q_PROPERTY(bool waConnected READ waConnected NOTIFY waStatusChanged)
    Q_PROPERTY(bool loggedIn READ loggedIn NOTIFY waStatusChanged)
    Q_PROPERTY(QString ownJid READ ownJid NOTIFY waStatusChanged)
    Q_PROPERTY(QString networkType READ networkType NOTIFY waStatusChanged)

public:
    explicit IpcBridge(QObject *parent = nullptr);
    ~IpcBridge() override;

    bool daemonConnected() const { return m_daemonConnected; }
    bool waConnected() const { return m_waConnected; }
    bool loggedIn() const { return m_loggedIn; }
    QString ownJid() const { return m_ownJid; }
    QString networkType() const { return m_networkType; }

    Q_INVOKABLE void connectToDaemon();
    Q_INVOKABLE int call(const QString &method, const QVariantMap &params = QVariantMap());
    Q_INVOKABLE void copyToClipboard(const QString &text);
    Q_INVOKABLE QString formatFileSize(qint64 bytes) const;
    Q_INVOKABLE bool openLocalFile(const QString &path) const;

signals:
    void daemonConnectedChanged();
    void waStatusChanged();
    void rpcResult(int id, const QVariant &result);
    void rpcError(int id, const QString &message);
    void newMessage(const QVariantMap &message);
    void mediaUpdated(const QVariantMap &message);
    void chatsUpdated();
    void historySynced(const QStringList &chatJids);
    void pairingSuccess(const QString &jid);
    void pairingError(const QString &message);
    void networkChanged(const QString &previous, const QString &current);
    void presenceUpdated(const QVariantMap &presence);
    void receiptUpdated(const QVariantMap &receipt);
    void reactionUpdated(const QVariantMap &reaction);
    void callStateChanged(const QVariantMap &callState);
    void chatDeleted(const QString &jid);
    void historySyncStatusChanged(const QVariantMap &status);

private slots:
    void onSocketConnected();
    void onSocketDisconnected();
    void onSocketError(QLocalSocket::LocalSocketError socketError);
    void onReadyRead();
    void tryReconnect();

private:
    QString resolveSocketPath() const;
    void maybeSpawnDaemon();
    void handleJsonLine(const QByteArray &line);
    void updateStatusFromMap(const QVariantMap &map);

    QLocalSocket *m_socket = nullptr;
    QTimer *m_reconnectTimer = nullptr;
    QByteArray m_readBuffer;
    int m_nextId = 1;
    bool m_daemonConnected = false;
    bool m_spawnAttempted = false;

    bool m_waConnected = false;
    bool m_loggedIn = false;
    QString m_ownJid;
    QString m_networkType = QStringLiteral("none");
};
