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
| `SGE_ROOT` | `--sge-root` | Да | `/fs/GE` | Абсолютный путь к установке Grid Engine, доступный бэкенду. Используется для получения заданий. |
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
export SGE_ROOT='/fs/GE'
# При необходимости задайте необязательные параметры:
# export AGEUI_USETLS=true
# export AGEUI_LDAP_CA_FILE='/path/to/ldap-ca.pem'
# export AGEUI_ORIGIN='https://ageui.example.org'
# export SGE_CELL='default'
# . "$SGE_ROOT/$SGE_CELL/common/settings.sh"
./bin/ageui-backend
```

После сборки через Nix используйте `./result/bin/ageui-backend`.

Пример запуска с флагами и StartTLS:

```sh
./bin/ageui-backend --ldap-uri=ldap://ldap.example.org \
  --ldap-user-dn='uid={username},ou=People,dc=example,dc=org' \
  --use-tls --ldap-ca-file=/path/to/ldap-ca.pem --sge-root=/fs/GE
```

Переменные `LDAP_URI`, `LDAP_USER_DN` и `LDAP_CA_FILE` переименованы: добавьте к ним префикс `AGEUI_` или используйте соответствующие флаги.

## Обновление заданий

Бэкенд определяет архитектуру через `$SGE_ROOT/util/arch` и от имени своего системного пользователя выполняет `qstat -xml -u '*'` из установки Grid Engine. У этого пользователя должен быть доступ к списку заданий кластера. При необходимости загрузите `settings.sh`, чтобы настроить порт qmaster и библиотеки Grid Engine.

Первый снимок загружается при запуске. При ошибке или тайм-ауте в 10 секунд бэкенд пишет `grid_engine_check_failed` и завершает запуск. После старта каждая реплика обновляет один общий снимок раз в 30 секунд. При временной ошибке обновления она отдаёт последний доступный снимок с предупреждением.

Активная вкладка обновляет список каждые 45–75 секунд. Скрытая вкладка приостанавливает опрос. При 1000 активных вкладок средняя ожидаемая нагрузка на API составляет около 17 запросов в секунду, а частота вызовов `qstat` остаётся прежней.
