<div align="center">

# Lane

**Инструменты для домашней сети на своём сервере**

[English](README.md) · **Русский**

[![CI](https://github.com/dmitriy1ebedev/lane/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/dmitriy1ebedev/lane/actions/workflows/ci.yml)
[![Public audit](https://github.com/dmitriy1ebedev/lane/actions/workflows/public-audit.yml/badge.svg?branch=main)](https://github.com/dmitriy1ebedev/lane/actions/workflows/public-audit.yml)
[![Go version](https://img.shields.io/github/go-mod/go-version/dmitriy1ebedev/lane?style=flat-square)](go.mod)
[![GitHub stars](https://img.shields.io/github/stars/dmitriy1ebedev/lane?style=flat-square)](https://github.com/dmitriy1ebedev/lane/stargazers)

</div>

Lane объединяет инвентаризацию устройств, проверки сервисов, решения по
гостевому доступу и диагностику. Драйверы и интеграции подключаются явно.
С сохранёнными данными можно работать офлайн.

[Быстрый старт](#быстрый-старт) · [План развития](docs/ROADMAP.md) · [Сборки CI](docs/RELEASE_EVIDENCE.md) · [Как помочь](CONTRIBUTING.md)

## Что уже работает

- [Планирование и сравнение DNS-записей](docs/DNS.md#first-run-plan-and-compare-dns-records) по локальным файлам.
- [Диагностика, сравнение снимков и HTML-отчёт](docs/STATUS.md) по сохранённым данным.
- [Хронология инцидентов](README.md#offline-incident-timeline) и [пример восстановления](docs/TRANSACTIONS.md#walk-through-success-and-recovery).
- [Создание модуля и проверка драйвера чтения](docs/MODULE_AUTHOR_GUIDE.md).

## Быстрый старт

Из корня репозитория, с версией Go из [go.mod](go.mod):

```sh
go build -buildvcs=false -o lane ./cmd/lane
./lane version
./lane status
```

Пройдите [пример с тестовыми DNS-записями](docs/DNS.md#first-run-plan-and-compare-dns-records)
или скачайте [сборку из CI](docs/RELEASE_EVIDENCE.md).

## Документация и вклад

- [Устройства](docs/INVENTORY.md), [проверки сервисов](docs/HEALTH.md) и [гостевой доступ](docs/GUEST.md).
- [Транзакции и откат](docs/TRANSACTIONS.md), [выпуски](docs/RELEASES.md) и [совместимость](docs/COMPATIBILITY.md).
- [Архитектура](docs/ARCHITECTURE.md) и [полный список пакетов](README.md#layout).
- [Открытые задачи](https://github.com/dmitriy1ebedev/lane/issues) и [руководство для участников](CONTRIBUTING.md).

Каждое изменение проходит CI и публичный аудит. Секреты, сертификаты и
данные конкретной сети остаются вне публичного экспорта.
