[English](README.md) · **Русский**

![Micro · The CMS for AI agents](.github/assets/micro.jpg)

[![v1.0.0](.github/assets/release.svg)](https://github.com/qubeekio/micro/releases/tag/v1.0.0) [![22 MCP tools](.github/assets/mcp.svg)](#как-подключить-агента) [![Go 1.26+](.github/assets/go.svg)](#библиотека-go) [![Docker](.github/assets/docker.svg)](#docker-без-compose)

[![SQLite](.github/assets/sqlite.svg)](#базы-данных) [![PostgreSQL](.github/assets/postgresql.svg)](#базы-данных) [![MySQL](.github/assets/mysql.svg)](#базы-данных) [![MariaDB](.github/assets/mariadb.svg)](#базы-данных)

**Micro хранит материалы вашего сайта.** Попросите ИИ-ассистента написать статью, проверьте текст и опубликуйте его. Если завтра вы начнёте править статью, читатели по-прежнему будут видеть одобренную версию.

За оформление отвечает ваш сайт. Micro отдаёт ему данные в формате JSON. Вы сами описываете в YAML, какие поля есть у статьи, новости или товара. Ассистент редактирует их через MCP (протокол подключения инструментов к ИИ), а ваше приложение может делать то же самое через REST. Самому Micro не нужен ключ от нейросети.

[Быстрый старт](#быстрый-старт) · [Подключение агента](#как-подключить-агента) · [Предпросмотр](#предпросмотр) · [Linux](#установка-на-linux) · [Переводы](#переводы) · [Go](#библиотека-go) · [Развёртывание](examples/deploy/README.md)

## Быстрый старт

Опубликуем одну статью на вашем компьютере. Понадобятся Docker с Compose, терминал Linux или macOS и curl. Сайт и ИИ-ассистент для примера не нужны.

### Запустите Micro

Команды ниже создают новый сайт. Если вы клонировали репозиторий, перейдите к разделу [Запуск из исходников](#запуск-из-исходников).

Выполните команды в одном терминале. Команда `init` создаёт проект один раз. Для повторного запуска достаточно `docker compose up -d --wait` из каталога проекта.

```sh
mkdir -m 700 my-site && cd my-site
docker run --rm --user "$(id -u):$(id -g)" -v "$PWD:/work" -w /work ghcr.io/qubeekio/micro:1.0.0 init
docker compose up -d --wait
curl -fsS http://127.0.0.1:8080/api/v1/articles
```

Ответ `{"items":[],"total":0}` означает, что всё работает. Список пуст, потому что вы пока ничего не опубликовали.

В файле [collections/articles.yaml](examples/collections/articles.yaml) описана коллекция статей: какие поля можно заполнить, какие обязательны и какие видны только редакции. После изменения схемы перезапустите Micro. Базу SQLite и медиафайлы Compose хранит в отдельном томе. Команда `docker compose down` остановит сервис и сохранит данные.

В `.micro.env` лежат два ключа. Редактор может сохранять черновики, администратор может их публиковать. Не добавляйте файл в Git и не отправляйте его в чат.

### Сохраните черновик

```sh
APP_EDITOR_TOKEN=$(awk -F= '$1=="APP_EDITOR_TOKEN" {print $2}' .micro.env)
curl -fsS http://127.0.0.1:8081/manage/articles \
  -H "Authorization: Bearer $APP_EDITOR_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"title":"Hello","slug":"hello","notes":"Private"}'
```

В ответе найдите `id` (номер статьи), `revision` (номер правки) и `published` (опубликована ли запись). Для первой статьи это `1`, `1` и `false`. Откройте [публичный список статей](http://127.0.0.1:8080/api/v1/articles). Он всё ещё пуст.

### Опубликуйте статью

Сначала проверьте текст. В адресе `/1/publish` единица означает номер статьи, а в `If-Match: 1` — номер проверенной правки. Если кто-то успел изменить черновик, Micro отклонит запрос. Прочитайте новую версию, прежде чем повторять публикацию.

```sh
APP_TOKEN=$(awk -F= '$1=="APP_TOKEN" {print $2}' .micro.env)
curl -fsS -X POST http://127.0.0.1:8081/manage/articles/1/publish \
  -H "Authorization: Bearer $APP_TOKEN" -H 'If-Match: 1'
unset APP_TOKEN
curl -fsS http://127.0.0.1:8080/api/v1/articles
```

Последняя команда показывает, что получит сайт. Публикация стала второй версией статьи. Внутреннюю заметку `notes` читатели не увидят.

```json
{"items":[{"id":1,"revision":2,"published":true,"data":{"slug":"hello","title":"Hello"}}],"total":1}
```

## Как подключить агента

`tools/list` показывает только инструменты, доступные с вашим токеном и настройками сервера. Для изображений передайте ID из `media_upload` в `media_render` (результат — JPEG или WebP). Для `media_preview` и публикации администратором через `media_publish` используйте ID обработанной версии.

В настройках MCP-клиента на том же компьютере добавьте HTTP-сервер `http://127.0.0.1:8082/mcp`. Скопируйте из `.micro.env` в хранилище секретов клиента только значение `APP_EDITOR_TOKEN`. Настройте заголовок `Authorization: Bearer <токен-редактора>`.

Попробуйте на статье из примера:

> Найди статью со slug `hello`. Замени заголовок на «Привет от команды», адрес не меняй. Сохрани черновик и покажи номер статьи и номер правки.

Агент проверит поля (`collection_describe`), найдёт статью (`content_list`), прочитает её (`content_get`) и сохранит правку (`content_patch`). Проверьте новый заголовок командой ниже. В публичном списке останется «Hello».

```sh
curl -fsS -H "Authorization: Bearer $APP_EDITOR_TOKEN" http://127.0.0.1:8081/manage/articles/1
```

## Предпросмотр

Чтобы показать черновик коллеге, разместите на своём сайте [страницу предпросмотра](examples/preview/index.html). Укажите её настоящий адрес вместо `https://site/preview/`. Нужен HTTPS, кроме локальных адресов. Ключ подписи должен быть отдельным, не короче 32 байт.

```sh
export APP_PREVIEW_SECRET="$(openssl rand -hex 32)"
export APP_PREVIEW_URL=https://site/preview/
docker compose up -d --wait
```

Попросите агента вызвать `content_preview` с коллекцией, ID и ревизией или выполните запрос, подставив актуальный номер правки в `If-Match`:

```sh
curl -fsS -X POST http://127.0.0.1:8081/manage/articles/1/preview \
  -H "Authorization: Bearer $APP_EDITOR_TOKEN" -H 'If-Match: 1'
```

Любой, у кого есть ссылка `url`, сможет увидеть именно эту правку без приватных полей в течение 30 минут. Новые правки ссылку не изменят. Удаление записи, смена ключа или изменение состава видимых полей могут сделать ссылку недействительной раньше.

Своя страница должна убрать `#preview=TOKEN` из адреса и отправить токен в `Authorization: Bearer TOKEN` на `GET /api/v1/preview/content` через прокси того же домена или сервер сайта. Покажите `data` в шаблоне сайта. Для страницы задайте `Cache-Control: no-store` и `X-Robots-Tag: noindex`.

## Порты и права

| Кому нужен доступ | Адрес | Что доступно |
| --- | --- | --- |
| Сайту | `http://127.0.0.1:8080/api/v1/articles` | Опубликованные статьи без авторизации |
| Редакции | `http://127.0.0.1:8081/manage` | Управление через REST по токену |
| Агенту | `http://127.0.0.1:8082/mcp` | Те же права через MCP |

Редактор работает с черновиками, историей, переводами и медиафайлами. Только администратор может публиковать материалы и медиафайлы, снимать записи с публикации и удалять их. Для управления нужен `APP_TOKEN`. Необязательный `APP_EDITOR_TOKEN` должен отличаться от него. Каждый токен должен быть не короче 32 байт.

Не открывайте порты управления в интернет. Для удалённого доступа используйте защищённый туннель. Compose открывает порты только на локальном адресе компьютера, но внутри сети Docker они доступны другим контейнерам. Подключайте только доверенные сервисы.

Адреса задают `APP_PUBLIC_ADDR`, `APP_MANAGE_ADDR` и `APP_MCP_ADDR`. Чтобы оставить только публичный API, запустите `APP_MANAGE_ENABLED=false APP_MCP_ENABLED=false docker compose up -d`. Для отключения публичного API есть `APP_PUBLIC_ENABLED=false`. Оставьте хотя бы один интерфейс включённым.

## Запуск из исходников

В корне репозитория скопируйте [`.env.example`](.env.example) в `.env`. Дважды выполните `openssl rand -hex 32`. Вставьте первый результат в `APP_TOKEN`, второй — в `APP_EDITOR_TOKEN` в файле `.env`. Не передавайте этот файл другим людям.

```sh
docker compose up -d --build --wait
curl -fsS http://127.0.0.1:8080/api/v1/articles
```

В этом режиме Micro берёт схемы из `examples/collections`. Запускать `micro init` не нужно. В примерах выше используйте `.env` вместо `.micro.env`.

## Docker без Compose

После `init` вместо `docker compose up` можно запустить контейнер вручную. Этот пример использует отдельный том. Для каждого сайта нужен свой том. Если подключаете каталог компьютера к `/data`, разрешите запись пользователю с UID 1000.

```sh
docker run --rm --env-file .micro.env \
  -p 127.0.0.1:8080:8080 -p 127.0.0.1:8081:8081 -p 127.0.0.1:8082:8082 \
  -v micro-data:/data -v "$PWD/collections:/config:ro" \
  ghcr.io/qubeekio/micro:1.0.0
```

## Базы данных

По умолчанию Micro использует SQLite. Для внешней базы создайте пользователя с правом изменять схему, читать и записывать данные. Передайте `APP_DB_DSN` как секрет. Смена драйвера не переносит существующие данные.

| `APP_DB_DRIVER` | Проверено с | Пример `APP_DB_DSN` |
| --- | --- | --- |
| `sqlite` | Встроенная SQLite | `/data/micro.db` |
| `postgres` | PostgreSQL 17 | `postgres://user:password@db:5432/micro?sslmode=verify-full` |
| `mysql` | MySQL 8.4 | `user:password@tcp(db:3306)/micro?charset=utf8mb4&tls=true` |
| `mariadb` | MariaDB 10.11 | `user:password@tcp(db:3306)/micro?charset=utf8mb4&tls=true` |

Для сетевых примеров нужен доверенный сертификат на имя `db`. MySQL и MariaDB используют один драйвер.

## Установка на Linux

Для Debian 13 скачайте из [одного релиза](https://github.com/qubeekio/micro/releases/tag/v1.0.0) архив под вашу архитектуру (`amd64` или `arm64`) и `SHA256SUMS` в пустую папку. Выполните в ней:

```sh
sudo apt-get install libvips42t64 ca-certificates
sha256sum --check --ignore-missing SHA256SUMS
tar -xzf "micro-v1.0.0-linux-$(dpkg --print-architecture).tar.gz"
sudo install -m 0755 micro /usr/local/bin/micro
mkdir -m 700 my-site && cd my-site
micro init
micro validate
micro serve
```

Запускайте `micro serve` от владельца проекта. Micro прочитает `.micro.env`, схемы из `collections/` и данные из `data/`. Переменные окружения имеют приоритет. Если задать `APP_SCHEMA_DIR`, автоматический поиск проекта отключится: передайте токены через окружение.

`micro validate` проверяет схемы без подключения к базе. `micro healthcheck` проверяет доступность включённых интерфейсов. `micro schema fields` покажет типы полей, а `micro schema new pages --field title:string:required` выведет пример YAML. Для своей панели управления можно получить описание полей командой `micro schema admin articles --dir collections --format ts`.

### Изменение схемы

Перед обновлением схем остановите старые экземпляры. При записи с устаревшим описанием полей работающий экземпляр получит конфликт, но его перезапуск со старыми манифестами может снова активировать старую схему. Перед удалением полей сделайте резервную копию.

Храните большие идентификаторы строками. При записи и фильтрации JSON сервер отклоняет числа за пределами ±9 007 199 254 740 991 и значения, которые меняются при преобразовании в float64 и обратно.

## Переводы

Создайте `collections/i18n.yaml`:

```yaml
i18n: {default: en, locales: [en, ru], fallback: false}
```

Укажите `localized: true` для полей верхнего уровня, которые нужно переводить, например `title`. Проверьте схемы и перезапустите сервер. Сначала создайте оригинал на английском. Для чтения перевода добавьте к запросу `?locale=ru`.

В терминале с установленным `micro` задайте `APP_MANAGE_ADDR` и экспортируйте токен редактора:

```sh
export APP_MANAGE_ADDR=127.0.0.1:8081
export APP_EDITOR_TOKEN
micro i18n status --collection articles --locale ru
micro i18n export --collection articles --locale ru > ru.json
# Переведите только items[].data, оставьте номера правок без изменений.
micro i18n import --collection articles --locale ru < ru.json
```

`missing` вместо `status` покажет отсутствующие переводы, `outdated` — устаревшие. Не публикуйте файл экспорта. Импорт пропускает пустые данные и создаёт только черновики. Если оригинал или перевод изменился, повторите экспорт. При обновлении через REST передайте `If-Match` для перевода и `If-Source-Match` для оригинала, для MCP укажите `source_revision`.

Для отсутствующего перевода `revision` равна нулю, если перевода никогда не было, иначе это номер последнего удаления. При создании CLI передаёт этот номер в `If-Translation-Match`, а ревизию оригинала — в `If-Match`. Для защиты от устаревшего импорта обновите и CLI, и сервер. При сравнении изменений отсутствие необязательного поля оригинала равнозначно `null`.

При `fallback: true` публичный фильтр по уникальному локализованному полю, например `slug`, отдаёт предпочтение совпадению на запрошенном языке. В списке без фильтра останутся обе записи.

## Библиотека Go

Чтобы работать без отдельного сервера, выполните `go get github.com/qubeekio/micro/core@v1.0.0`. Для сборки нужны cgo, компилятор C, pkg-config и заголовки libvips.

Прочитайте настройки через `core.Load()`, откройте хранилище через `core.Open(cfg, core.Extension{})`. Проверьте ошибки и запланируйте `defer runtime.Close()`. Для сайта используйте `runtime.Reader()`, для записи — `runtime.Write` только после проверки прав. Язык задаёт `core.WithLocale(ctx, "ru")`. Чтобы запустить и HTTP-интерфейсы, используйте `core.Run`.

### Чтение из приложения (ветка разработки, не v1.0.0)

Публичным обработчикам передавайте `runtime.Public()`. Доступ к `runtime.Trusted()` и `runtime.Schema()` проверяйте в приложении: первый открывает черновики и приватную историю, второй возвращает независимую копию полной схемы. Прежний `runtime.Reader()` поддерживается.

```go
page, err := runtime.Trusted().History(ctx, "posts", id, core.HistoryOptions{Limit: 10})
if err != nil { return err }
if len(page.Items) == 0 { return core.ErrNotFound }
revision := page.Items[0].Record.Revision
record, err := runtime.Trusted().Revision(ctx, "posts", id, revision)
```

История включает удаления. Ненулевой `page.Next` передавайте в `Before` следующей страницы (по умолчанию 20 записей, максимум 100). Перевод использует историческую базовую ревизию оригинала без подстановки другого языка. Полный пример на временной БД: `go test ./core -run TestReadCapabilities`.

Оба режима поддерживают `GetMany(ctx, "posts", ids)` и `Resolve(ctx, refs)` (до 4096 входных ссылок, по 500 на запрос к одной коллекции). Отсутствующие и невидимые ID пропускаются. `Lookup(ctx, "posts", "slug", "intro")` сверяет уникальную строку с выбранным снимком; публичный поиск запрещает приватные и условные поля. Для экспорта по возрастанию ID вызывайте `Scan(ctx, "posts", core.ScanOptions{AfterID: cursor, Limit: 200})` и присваивайте `cursor = page.Next` до нуля (по умолчанию 100, максимум 500). Между запросами данные могут меняться. Пример: `go test ./core -run TestBatchReads`.

Для единого снимка нескольких коллекций используйте `runtime.Public().View(ctx, func(v *core.PublicView) error { /* чтение через v */ return nil })` или доверенный аналог. Внутри функции читайте только через `v`; не сохраняйте его, не открывайте вложенные снимки и не вызывайте внешние сервисы. В SQLite у каждого runtime одно соединение. Ограничивайте время работы контекстом. Пример с конкурентной записью: `go test ./core -run TestReadView`.

### Транзакционные проверки

Используйте `core.OpenWith(cfg, core.WithExtension(ext), core.WithPolicy(check))` для встраивания и `core.RunWith` для штатных транспортов. Установите одинаковую политику на всех процессах записи. `BeforeWrite` по-прежнему работает до транзакции. Проверка вызывается один раз на запрошенную операцию после валидации, до фиксации. `Before` и `After` содержат доверенные снимки рабочей и опубликованной версий для точной локали без подстановки. Отсутствующий снимок равен nil. Изменение этих копий не влияет на запись.

```go
func check(ctx context.Context, v *core.WriteView, c core.Change) error {
    if c.Action == "publish" && c.Collection == "posts" && c.After.Live.Data["approved"] != true {
        return core.ErrForbidden
    }
    return nil
}
```

Ошибка откатывает всю операцию, включая зависимые удаления переводов. Читайте через `v` только внутри функции, не вызывайте runtime или сторонние сервисы. Чтение других документов не блокирует их конкурентное обновление. Пример: `go test ./core ./internal/api -run Policy`.

### Ссылки между документами (ветка разработки)

```yaml
name: posts
fields:
  author: {type: relation, collection: authors, required: true}
  related: {type: relation, collection: posts, multiple: true, max: 10}
```

Объявите `authors` в другом манифесте. Храните логические ID, например `{"author":1,"related":[3,7]}`. В упорядоченном списке до 100 разных ID. Ссылки верхнего уровня поддерживают `localized`, `private` и `publicWhen`; запрашивайте их отдельно, не через поиск, фильтры или сортировку. `field.Relation()` возвращает имя цели и признак множественности без изменения структуры Field из 1.x. Черновики могут ссылаться на черновики. При публикации цели обязательных публичных ссылок должны быть видимы. Перед удалением цели уберите ссылки из рабочих и опубликованных версий. Восстановление повторно проверяет ссылки. При импорте сопоставьте исходные ID с местными до записи ссылок. Индекс строится из активных ревизий; `runtime.RebuildRelations(ctx)` пересоздаёт его с блокировкой записи. До включения связей обновите все пишущие процессы. Пример: `go test ./core -run TestRelationIntegrity`.

Запрашивайте один шаг: `edges, err := v.Outgoing(ctx, refs, core.RelationQuery{Fields: []string{"related"}})` или `v.Incoming(ctx, refs, core.RelationQuery{FromCollection: "posts"})`. Получите документы по `edge.Target` или `edge.Source` через `v.Resolve` в том же снимке. До 500 входных ссылок; страницы задают `Offset` и `Limit` (по умолчанию 100, максимум 500). Порядок: коллекция источника, ID, поле, видимая позиция. Публичные ответы и предпросмотр пропускают недоступные одиночные ссылки и убирают пропуски в списках. При обходе циклов ограничивайте число узлов и отмечайте посещённые. Пример: `go test ./core -run TestRelationVisibility`.

## Участие в проекте

[Как предложить правку](CONTRIBUTING.md) · [Правила общения](CODE_OF_CONDUCT.md) · [История изменений](CHANGELOG.md) · [Сообщить об уязвимости приватно](SECURITY.md)

[Apache License 2.0](LICENSE) · [Уведомления](NOTICE) · [Сторонние компоненты](THIRD_PARTY_NOTICES.md) · © 2026 [Qubeek.io](https://qubeek.io)
