#pragma once

#include <QHash>
#include <QObject>
#include <QString>
#include <QVariantList>

struct LanguagePack {
    QString code;
    QString nativeName;
    QString nameKey;
    QString version;
    QString sourcePath;
    QHash<QString, QString> translations;
};

class TranslationManager : public QObject
{
    Q_OBJECT
    Q_PROPERTY(QString language READ language WRITE setLanguage NOTIFY languageChanged)
    Q_PROPERTY(QString currentNativeName READ currentNativeName NOTIFY languageChanged)
    Q_PROPERTY(QString currentLocalizedName READ currentLocalizedName NOTIFY languageChanged)
    Q_PROPERTY(QVariantList availableLanguages READ availableLanguages NOTIFY availableLanguagesChanged)
    Q_PROPERTY(int revision READ revision NOTIFY languageChanged)

public:
    explicit TranslationManager(QObject *parent = nullptr);

    QString language() const { return m_language; }
    QString currentNativeName() const;
    QString currentLocalizedName() const;
    QVariantList availableLanguages() const;
    int revision() const { return m_revision; }

    Q_INVOKABLE bool setLanguage(const QString &code);
    Q_INVOKABLE QString tr(const QString &key) const;
    Q_INVOKABLE void reloadPacks();

signals:
    void languageChanged();
    void availableLanguagesChanged();

private:
    void loadPacksFromDirectory(const QString &dirPath);
    void loadPackFile(const QString &filePath);

    QHash<QString, LanguagePack> m_packs;
    QString m_language = QStringLiteral("pl");
    int m_revision = 0;
};
