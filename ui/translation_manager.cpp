#include "translation_manager.h"

#include <QCoreApplication>
#include <QDebug>
#include <QDir>
#include <QFile>
#include <QJsonDocument>
#include <QJsonObject>
#include <QSettings>
#include <QStandardPaths>
#include <QVariantMap>

#include <algorithm>

TranslationManager::TranslationManager(QObject *parent)
    : QObject(parent)
{
    reloadPacks();

    QSettings settings;
    const QString saved = settings.value(QStringLiteral("ui/language")).toString().trimmed().toLower();
    if (!saved.isEmpty() && m_packs.contains(saved)) {
        m_language = saved;
    } else if (m_packs.contains(QStringLiteral("pl"))) {
        m_language = QStringLiteral("pl");
    } else if (!m_packs.isEmpty()) {
        m_language = m_packs.keys().first();
    }
}

void TranslationManager::reloadPacks()
{
    m_packs.clear();

    // 1. Embedded fallback packs in Qt resources
    loadPacksFromDirectory(QStringLiteral(":/i18n"));

    // 2. Installed separate pack files next to app installation (<click>/i18n and <bin>/i18n)
    const QString binDir = QCoreApplication::applicationDirPath();
    loadPacksFromDirectory(QDir(binDir).filePath(QStringLiteral("../i18n")));
    loadPacksFromDirectory(QDir(binDir).filePath(QStringLiteral("i18n")));

    // 3. User-installed or custom override packs in writable AppDataLocation/i18n
    const QString appData = QStandardPaths::writableLocation(QStandardPaths::AppDataLocation);
    if (!appData.isEmpty()) {
        loadPacksFromDirectory(QDir(appData).filePath(QStringLiteral("i18n")));
    }

    emit availableLanguagesChanged();
}

void TranslationManager::loadPacksFromDirectory(const QString &dirPath)
{
    QDir dir(dirPath);
    if (!dir.exists()) {
        return;
    }
    const QStringList files = dir.entryList(QStringList() << QStringLiteral("*.json"), QDir::Files, QDir::Name);
    for (const QString &fileName : files) {
        loadPackFile(dir.filePath(fileName));
    }
}

void TranslationManager::loadPackFile(const QString &filePath)
{
    QFile f(filePath);
    if (!f.open(QIODevice::ReadOnly)) {
        qWarning() << "[i18n] cannot open language pack:" << filePath;
        return;
    }

    QJsonParseError err;
    const QJsonDocument doc = QJsonDocument::fromJson(f.readAll(), &err);
    if (err.error != QJsonParseError::NoError || !doc.isObject()) {
        qWarning() << "[i18n] invalid language pack JSON:" << filePath << err.errorString();
        return;
    }

    const QJsonObject root = doc.object();
    const QString code = root.value(QStringLiteral("code")).toString().trimmed().toLower();
    if (code.isEmpty()) {
        qWarning() << "[i18n] language pack missing 'code':" << filePath;
        return;
    }

    LanguagePack pack;
    pack.code = code;
    pack.nativeName = root.value(QStringLiteral("native_name")).toString().trimmed();
    if (pack.nativeName.isEmpty()) {
        pack.nativeName = code.toUpper();
    }
    pack.nameKey = root.value(QStringLiteral("name_key")).toString().trimmed();
    if (pack.nameKey.isEmpty()) {
        pack.nameKey = pack.nativeName;
    }
    pack.version = root.value(QStringLiteral("version")).toString().trimmed();
    pack.sourcePath = filePath;

    const QJsonObject trObj = root.value(QStringLiteral("translations")).toObject();
    pack.translations.reserve(trObj.size());
    for (auto it = trObj.constBegin(); it != trObj.constEnd(); ++it) {
        if (it.value().isString()) {
            pack.translations.insert(it.key(), it.value().toString());
        }
    }

    m_packs.insert(code, pack);
}

QString TranslationManager::currentNativeName() const
{
    const auto it = m_packs.constFind(m_language);
    if (it != m_packs.constEnd()) {
        return it.value().nativeName;
    }
    return m_language.toUpper();
}

QString TranslationManager::currentLocalizedName() const
{
    const auto it = m_packs.constFind(m_language);
    if (it != m_packs.constEnd()) {
        return tr(it.value().nameKey);
    }
    return m_language.toUpper();
}

QVariantList TranslationManager::availableLanguages() const
{
    // Keep core packs in a clear deterministic order, followed by any extra user packs
    static const QStringList preferredOrder = {
        QStringLiteral("en"),
        QStringLiteral("pl"),
        QStringLiteral("ru"),
        QStringLiteral("de"),
        QStringLiteral("da"),
        QStringLiteral("fr")
    };

    QStringList orderedCodes;
    for (const QString &code : preferredOrder) {
        if (m_packs.contains(code)) {
            orderedCodes.append(code);
        }
    }
    QStringList extras;
    for (auto it = m_packs.constBegin(); it != m_packs.constEnd(); ++it) {
        if (!orderedCodes.contains(it.key())) {
            extras.append(it.key());
        }
    }
    std::sort(extras.begin(), extras.end());
    orderedCodes.append(extras);

    QVariantList out;
    out.reserve(orderedCodes.size());
    for (const QString &code : orderedCodes) {
        const LanguagePack &p = m_packs.value(code);
        QVariantMap item;
        item.insert(QStringLiteral("code"), p.code);
        item.insert(QStringLiteral("nativeName"), p.nativeName);
        item.insert(QStringLiteral("localizedName"), tr(p.nameKey));
        item.insert(QStringLiteral("version"), p.version);
        out.append(item);
    }
    return out;
}

bool TranslationManager::setLanguage(const QString &code)
{
    const QString norm = code.trimmed().toLower();
    if (!m_packs.contains(norm)) {
        qWarning() << "[i18n] requested unknown language pack:" << code;
        return false;
    }

    QSettings settings;
    settings.setValue(QStringLiteral("ui/language"), norm);

    if (m_language == norm) {
        return true;
    }

    m_language = norm;
    m_revision++;
    emit languageChanged();
    emit availableLanguagesChanged();
    return true;
}

QString TranslationManager::tr(const QString &key) const
{
    const auto packIt = m_packs.constFind(m_language);
    if (packIt != m_packs.constEnd()) {
        const auto trIt = packIt.value().translations.constFind(key);
        if (trIt != packIt.value().translations.constEnd() && !trIt.value().isEmpty()) {
            return trIt.value();
        }
    }
    return key;
}
