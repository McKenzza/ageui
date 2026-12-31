# Вход через OpenID Connect

[Документация](README.md) · [English](../en/oidc.md)

AgeUI использует один OIDC-провайдер на установку. Для проверки оставьте текущие параметры LDAP и задайте `AGEUI_AUTH_MODE=both`. При обязательной MFA используйте `oidc`, поскольку прямой вход по паролю обходит политику MFA провайдера. В режиме `oidc` настройки LDAP не требуются, а `POST /api/login` возвращает 403. По умолчанию действует `ldap`.

## Настройка провайдера

1. Создайте конфиденциальный клиент для AgeUI. Включите Authorization Code Flow с PKCE S256 и ответом через GET (query). Зарегистрируйте точный redirect URI `https://ageui.example.org/api/auth/oidc/callback`. Замените адрес на внешний HTTPS-адрес AgeUI.
2. Разрешите вход только пользователям кластера. В ID-токен включите уникальный, недоступный для редактирования пользователем атрибут логина. Его значение должно точно совпадать с LDAP uid и владельцем в qstat и accounting. Этот атрибут определяет доступ к задачам и профилю. AgeUI не перепроверяет его в LDAP, не меняет регистр и не отбрасывает домен. Допустимы от 1 до 255 латинских букв, цифр, символов подчёркивания, дефисов и точек. Первый символ не может быть точкой или дефисом.
3. Для [Keycloak](https://www.keycloak.org/securing-apps/oidc-layers) используйте realm с существующей федерацией OpenLDAP, включите Client authentication и Standard flow. Если preferred_username отличается от uid, сопоставьте LDAP uid с атрибутом пользователя, доступным только для чтения. Через mapper клиента добавьте его в ID-токен как строку sge_uid и задайте `AGEUI_OIDC_USERNAME_CLAIM=sge_uid`.
4. Для [authentik](https://docs.goauthentik.io/add-secure-apps/providers/oauth2/) подключите LDAP Source к приложению через OAuth2/OpenID Provider. Выберите ключ подписи, задайте точный redirect URI и проверьте scope mapping для логина. Пример issuer — `https://auth.example.org/application/o/ageui/`. Скопируйте точное значение issuer из Discovery, включая конечный слеш, если он присутствует.

## Запуск

Задайте `AGEUI_ACCESS_URL` обоим процессам. Остальные параметры передайте только бэкенду. Оставьте существующие параметры Grid Engine и БД. Секрет поместите в файл, доступный только сервисной учётной записи бэкенда.

```sh
export AGEUI_ACCESS_URL=https://ageui.example.org
export AGEUI_AUTH_MODE=both
export AGEUI_OIDC_ISSUER=https://keycloak.example.org/realms/corp
export AGEUI_OIDC_CLIENT_ID=ageui
export AGEUI_OIDC_CLIENT_SECRET_FILE=/etc/ageui/oidc.secret
export AGEUI_OIDC_USERNAME_CLAIM=preferred_username
export AGEUI_OIDC_SCOPES="openid profile email"
export AGEUI_OIDC_PROVIDER_NAME=Keycloak
# export AGEUI_OIDC_CA_FILE=/etc/ageui/corporate-ca.pem
# export AGEUI_OIDC_REFRESH=true
# export AGEUI_OIDC_LOGOUT_MODE=optional
# export AGEUI_OIDC_AUTO_REDIRECT=true  # только для режима oidc
```

Эквивалентные ключи — `--auth-mode`, `--access-url`, `--oidc-issuer`, `--oidc-client-id`, `--oidc-client-secret-file`, `--oidc-username-claim`, `--oidc-scopes`, `--oidc-provider-name`, `--oidc-ca-file`, `--oidc-auto-redirect`. По умолчанию используются preferred_username, openid profile email, название SSO, системные доверенные CA и ручной вход. Дополнительный CA загружается из PEM. Изменения секрета требуют перезапуска.

## Проверка и эксплуатация

Проверьте `GET /api/auth/config` и вход в приватном окне. Сравните имя, свои задачи, историю и избранное с результатом LDAP-входа. Затем переключите все реплики на oidc. Для отката восстановите настройки LDAP и режим ldap. Смена режима не отзывает существующие сессии автоматически.

Внешний прокси должен передавать параметры callback, но исключать строку запроса и заголовки cookie из журналов. Бэкенду нужен HTTPS-доступ к Discovery, JWKS и token endpoint. Discovery загружается при первом входе. После ошибки повторите попытку через 15 секунд. В режиме HA задайте одинаковые настройки и cluster ID на всех репликах. При первом запуске нужны права на создание ageui_ha_oidc и индекса. Вход можно завершить на другой реплике. Без HA завершите вход на том же процессе. Запрос действителен пять минут. Новый вход в том же браузере заменяет предыдущую попытку.

AgeUI устанавливает HttpOnly Secure cookie на сеанс браузера. Серверный срок задаёт AGEUI_SESSION_TTL. Блокировка пользователя в провайдере не завершает уже открытую сессию AgeUI. Учитывайте это при выборе срока. После выхода и ошибок автоматическое перенаправление приостановлено.

В журнале ищите oidc_login и поле result. Метрики — ageui_oidc_login_total по результатам и ageui_oidc_callback_duration_seconds для обработки callback и неудачного начала входа.

## Обновление сессии через Refresh Token

По умолчанию `AGEUI_OIDC_REFRESH=true` (ключ `--oidc-refresh=true`). Разрешите выдачу Refresh Token клиенту у провайдера. AgeUI не добавляет `offline_access` автоматически. Если провайдер не выдал Refresh Token или обновление отключено, срок сессии по-прежнему определяется `AGEUI_SESSION_TTL`. LDAP работает как раньше.

Когда истечёт срок Access Token или ID Token, первый запрос к защищённому API запустит [обновление](https://openid.net/specs/openid-connect-core-1_0.html#RefreshTokens). При открытой вкладке это может быть автоматический запрос данных. Если провайдер вернул новый Refresh Token, AgeUI заменит предыдущий. Если в ответе нет ни срока Access Token, ни нового ID Token, следующая проверка запланирована через пять минут. Общий срок сессии с момента входа ограничен `AGEUI_SESSION_TTL`, даже при непрерывной работе.

При `invalid_grant` или несовпадении личности пользователя AgeUI завершает сеанс. При временной недоступности провайдера защищённый API возвращает `503` с `Retry-After: 10`. Выход остаётся доступен. Для диагностики ищите событие `oidc_refresh` с результатом `success`, `rejected` или `unavailable`.

Бэкенд хранит зашифрованные данные в памяти, а в HA — в `ageui_ha_session` PostgreSQL. При обновлении нужны права на добавление столбцов `refresh_at` и `refresh_data`. На всех репликах задайте одинаковые параметры OIDC и секрет клиента. Смена секрета или отключение обновления потребует повторного входа при следующей ротации существующего токена. Для сессий, созданных до обновления AgeUI, войдите заново.

## Выход через SSO

Зарегистрируйте в клиенте провайдера точный адрес возврата после выхода `https://ageui.example.org/login?logout=1`, подставив внешний адрес AgeUI. Параметр `logout=1` предотвращает автоматический повторный вход.

Настройте `AGEUI_OIDC_LOGOUT_MODE` или `--oidc-logout-mode` на всех репликах.

- `optional` (по умолчанию) показывает флажок «Забыть меня». Изначально он снят.
- `local` завершает только сеанс AgeUI.
- `always` запрашивает также выход из SSO при каждом выходе из OIDC-сессии.

AgeUI сначала завершает локальную сессию. Для [RP-Initiated Logout](https://openid.net/specs/openid-connect-rpinitiated-1_0.html) браузер открывает HTTPS-адрес `end_session_endpoint` из Discovery с `client_id` и `post_logout_redirect_uri`. AgeUI не хранит ID-токен для передачи в `id_token_hint`. Провайдер может запросить подтверждение или не поддерживать такой выход. Если адрес отсутствует, доступен только локальный выход. Если переход завершился ошибкой, сеанс провайдера может остаться активным.

Для LDAP выход локальный, без диалога. Способ входа отображается в настройках для сессий, созданных после обновления. Именованные фильтры, избранное и настройки сохраняются.

## Выход по уведомлению провайдера

В режимах `oidc` и `both` AgeUI поддерживает [Back-Channel Logout](https://openid.net/specs/openid-connect-backchannel-1_0.html) независимо от `AGEUI_OIDC_LOGOUT_MODE`.

1. В клиенте провайдера укажите Backchannel Logout URL `https://ageui.example.org/api/auth/oidc/backchannel-logout`, заменив домен на адрес AgeUI. Разрешите серверу провайдера отправлять POST по этому адресу без браузерной авторизации. Не записывайте тела запросов в журнал.
2. Для точечного выхода настройте передачу одинакового `sid` в ID-токене и Logout Token. Если уведомление содержит оба поля `sid` и `sub`, должны совпасть оба. Только `sub` завершает все OIDC-сеансы пользователя у данного провайдера и клиента в кластере. Сеансы LDAP сохраняются.
3. После обновления войдите заново. Завершите сеанс у провайдера и проверьте результат `oidc_backchannel_logout` в логе AgeUI. Следующий защищённый запрос со старой cookie должен вернуть `401`. Открытая страница обнаруживает выход при обновлении данных.

AgeUI проверяет подпись, издателя, аудиторию, `iat`, `exp`, `jti`, событие выхода и отсутствие `nonce`. Допускаются подписанные JWT возрастом до пяти минут с отклонением часов вперёд до минуты. Повторный `jti` не завершает новые сеансы. В HA при обновлении нужны права на изменение таблицы `ageui_ha_session` и создание индексов. В ней хранятся хеши идентификаторов. Старые сеансы без этих данных действуют до выхода или истечения срока.
