# Настройки запуска

Настройки можно передать флагами или переменными окружения. Флаги имеют приоритет. Например, `--use-tls=false` отключает TLS при `AGEUI_USETLS=true`. Список флагов каждого бинарника доступен через `--help`.

### Бэкенд

| Переменная | Флаг | Обязательность | Пример | Назначение |
| --- | --- | --- | --- | --- |
| `AGEUI_LDAP_URI` | `--ldap-uri` | Да | `ldap://ldap.example.org` | Адрес каталога. Для `ldaps://` требуется включить TLS. |
| `AGEUI_LDAP_USER_DN` | `--ldap-user-dn` | Да | `uid={username},ou=People,dc=example,dc=org` | Шаблон DN. Бэкенд подставляет имя из формы вместо `{username}` и выполняет LDAP bind от имени пользователя. |
| `AGEUI_LDAP_CA_FILE` | `--ldap-ca-file` | Нет | `/path/to/ldap-ca.pem` | PEM-файл доверенного центра сертификации LDAP. По умолчанию используется системное хранилище сертификатов. |
| `AGEUI_USETLS` | `--use-tls` | Нет | `true` | По умолчанию `false`. При включении `ldap://` использует StartTLS, а `ldaps://` устанавливает TLS сразу. |
| `AGEUI_BACKEND_LISTEN` | `--listen` | Нет | `127.0.0.1:8001` | Адрес прослушивания API. |
| `AGEUI_ORIGIN` | `--origin` | Для доступа через HTTPS-прокси | `https://ageui.example.org` | Внешний HTTPS origin без завершающего слеша. Бэкенд сверяет с ним заголовок `Origin` POST-запросов и ставит атрибут `Secure` для cookie. По умолчанию используется `http://127.0.0.1:8000`. |
| `SGE_ROOT` | `--sge-root` | Нет | `/fs/GE` | Абсолютный путь к установке Grid Engine, доступный бэкенду. Включает проверку подключения при старте. |
| `SGE_CELL` | `--sge-cell` | Нет | `default` | Имя ячейки Grid Engine. Если переменная не задана, `qstat` использует ячейку `default`. |

### Фронтенд

| Переменная | Флаг | Значение по умолчанию | Назначение |
| --- | --- | --- | --- |
| `AGEUI_FRONTEND_LISTEN` | `--listen` | `127.0.0.1:8000` | Адрес прослушивания веб-интерфейса. |
| `AGEUI_BACKEND_URL` | `--backend-url` | `http://127.0.0.1:8001` | HTTP(S)-адрес API без пути. |

## Примеры запуска

Без TLS простой LDAP bind передаёт пароль по сети без шифрования. Для защищённого соединения включите `--use-tls` и при необходимости укажите PEM-файл центра сертификации.

```sh
export AGEUI_LDAP_URI='ldap://ldap.example.org'
export AGEUI_LDAP_USER_DN='uid={username},ou=People,dc=example,dc=org'
# При необходимости задайте необязательные параметры:
# export AGEUI_USETLS=true
# export AGEUI_LDAP_CA_FILE='/path/to/ldap-ca.pem'
# export AGEUI_ORIGIN='https://ageui.example.org'
# export SGE_ROOT='/fs/GE'
# export SGE_CELL='default'
# . "$SGE_ROOT/$SGE_CELL/common/settings.sh"
./bin/ageui-backend
```

После сборки через Nix используйте `./result/bin/ageui-backend`.

Пример запуска с флагами и StartTLS:

```sh
./bin/ageui-backend --ldap-uri=ldap://ldap.example.org \
  --ldap-user-dn='uid={username},ou=People,dc=example,dc=org' \
  --use-tls --ldap-ca-file=/path/to/ldap-ca.pem
```

Переменные `LDAP_URI`, `LDAP_USER_DN` и `LDAP_CA_FILE` переименованы: добавьте к ним префикс `AGEUI_` или используйте соответствующие флаги.

При заданном `SGE_ROOT` или `--sge-root` бэкенд определяет архитектуру через `$SGE_ROOT/util/arch` и запускает `$SGE_ROOT/bin/<архитектура>/qstat -xml` от имени своего системного пользователя. На проверку отводится до 10 секунд. При ошибке бэкенд пишет `grid_engine_check_failed` в лог и завершает запуск. При необходимости загрузите `settings.sh`, чтобы настроить порт qmaster и библиотеки Grid Engine. Список заданий пока демонстрационный.
