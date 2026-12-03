# Переменные окружения

Задайте обязательные переменные в терминале, из которого запускается бэкенд. Значения LDAP в таблице приведены для примера.

| Переменная | Обязательность | Пример | Назначение |
| --- | --- | --- | --- |
| `LDAP_URI` | Да | `ldap://ldap.example.org` | Адрес каталога. Для `ldap://` используется StartTLS, для `ldaps://` TLS устанавливается сразу. |
| `LDAP_USER_DN` | Да | `uid={username},ou=People,dc=example,dc=org` | Шаблон DN. Бэкенд подставляет имя из формы вместо `{username}` и выполняет LDAP bind от имени пользователя. |
| `LDAP_CA_FILE` | Нет | `/path/to/ldap-ca.pem` | PEM-файл доверенного центра сертификации LDAP. По умолчанию используется системное хранилище сертификатов. |
| `AGEUI_ORIGIN` | Для доступа через HTTPS-прокси | `https://ageui.example.org` | Внешний HTTPS origin без завершающего слеша. Бэкенд сверяет с ним заголовок `Origin` POST-запросов и ставит атрибут `Secure` для cookie. По умолчанию используется `http://127.0.0.1:8000`. |
| `SGE_ROOT` | Нет | `/fs/GE` | Абсолютный путь к установке Grid Engine, доступный бэкенду. Включает проверку подключения при старте. |
| `SGE_CELL` | Нет | `default` | Имя ячейки Grid Engine. Если переменная не задана, `qstat` использует ячейку `default`. |

## Пример запуска

```sh
export LDAP_URI='ldap://ldap.example.org'
export LDAP_USER_DN='uid={username},ou=People,dc=example,dc=org'
# При необходимости задайте необязательные параметры:
# export LDAP_CA_FILE='/path/to/ldap-ca.pem'
# export AGEUI_ORIGIN='https://ageui.example.org'
# export SGE_ROOT='/fs/GE'
# export SGE_CELL='default'
# . "$SGE_ROOT/$SGE_CELL/common/settings.sh"
./bin/ageui-backend
```

После сборки через Nix используйте `./result/bin/ageui-backend`.

При заданном `SGE_ROOT` бэкенд определяет архитектуру через `$SGE_ROOT/util/arch` и запускает `$SGE_ROOT/bin/<архитектура>/qstat -xml` от имени своего системного пользователя. На проверку отводится до 10 секунд. При ошибке бэкенд пишет `grid_engine_check_failed` в лог и завершает запуск. При необходимости загрузите `settings.sh`, чтобы настроить порт qmaster и библиотеки Grid Engine. Список заданий пока демонстрационный.
