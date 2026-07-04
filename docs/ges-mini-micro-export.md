# GET /ges-report/mini-micro/export — экспорт сводки по мини- и микро-ГЭС

Эндпоинт генерирует Excel или PDF со сводкой ежедневной выработки и водного
режима **только для малых (mini) и микро (micro) ГЭС** за указанную дату. Файл
состоит из двух секций: **«Кичик ГЭСлар»** (mini) и **«микроГЭСлар»** (micro),
каждая со своим подытогом.

Под капотом вызывает `BuildDailyReport(date)` (тот же построитель, что и
`/ges-report/export`), затем разворачивает станции всех каскадов в единый список,
отбрасывает станции типа `ges` и без типа, оставляя только mini/micro, сортирует
и рендерит через шаблон `mini-micro-prod.xlsx`. Дополнительных SQL-запросов сверх
основного отчёта, планов, типов организаций и конфигов нет.

**Доступ:** только роли `sc` и `rais`. Для прочих ролей — **403 Forbidden**
(как у существующего `/ges-report/export`).

## Запрос

```http
GET /ges-report/mini-micro/export?date=YYYY-MM-DD&format=excel
Authorization: Bearer <token>
```

### Query params

| Параметр | Тип | Обязательно | По умолчанию | Описание |
| --- | --- | --- | --- | --- |
| `date` | `string` | да | — | Дата отчёта в формате `YYYY-MM-DD` |
| `format` | `string` | нет | `excel` | `excel` или `pdf` |

## Что в файле

Один лист. Структура: шапка (строки 1–6), секция **«Кичик ГЭСлар»** (mini) —
заголовок + строки станций + подытог, затем секция **«микроГЭСлар»** (micro) —
заголовок + строки станций + подытог. Колонка D по каждой станции — план с
начала года (YTD), см. ниже.

### Классификация станций (тип организации)

Тип берётся из m2m-связи организация↔тип (значения `ges`, `mini`, `micro`).
Правило раскладки станции по секциям:

- содержит `micro` → секция **micro** (приоритет);
- иначе содержит `mini` → секция **mini**;
- иначе (`ges` или без типа) → **пропускается**, в файл не попадает.

То есть станция с типами `["mini","micro"]` попадёт в секцию **micro**
(приоритет micro над mini).

### Сортировка

Внутри каждой секции станции упорядочены по `ges_config.sort_order` по
возрастанию, затем по имени станции. Станции без строки в `ges_config`
сортируются в конец секции.

### Колонка D — план (YTD)

`YTDPlan` каждой станции — сумма `ges_production_plan` за год отчёта по всем
месяцам `≤ месяц(date)`. Например, для `date=2026-07-04` берутся планы за
январь–июль. Источник — тот же `GetGESPlansForReport`, что и в основном
экспорте.

## Filename

- Excel: `GES-mini-micro-YYYY-MM-DD.xlsx` (например `GES-mini-micro-2026-07-04.xlsx`)
- PDF: `GES-mini-micro-YYYY-MM-DD.pdf`

## PDF

PDF собирается через headless LibreOffice (`soffice --convert-to pdf`) на
сервере — тот же путь, что и `/ges-report/export?format=pdf`. На дев-машине
должен быть установлен `soffice` (LibreOffice), иначе PDF-путь возвращает
**500 Internal Server Error**. На проде уже установлен.

Лист уже сверстан **landscape A4 fit-to-width** самим генератором (ориентация,
поля и `Print_Area` заданы в шаблоне/генераторе), поэтому handler перед
конвертацией ничего с версткой не делает — только сохраняет xlsx, конвертирует и
отдаёт PDF.

## Скачивание на фронте (blob)

Ответ — бинарный файл (не JSON). Скачивать как blob и сохранять под своим
именем, а не парсить как текст. Пример (аналогично
[discharge-summary-api.md](discharge-summary-api.md)):

```ts
const res = await fetch(
  `/ges-report/mini-micro/export?date=${date}&format=${format}`,
  { headers: { Authorization: `Bearer ${token}` } }
);
if (!res.ok) {
  // тело ошибки — JSON вида {"error": "..."}
  throw new Error((await res.json()).error);
}
const blob = await res.blob();
const url = URL.createObjectURL(blob);
const a = document.createElement('a');
a.href = url;
a.download = `GES-mini-micro-${date}.${format === 'pdf' ? 'pdf' : 'xlsx'}`;
a.click();
URL.revokeObjectURL(url);
```

## Пример (curl)

```bash
# Excel
curl -H "Authorization: Bearer $TOKEN" \
  "http://api.example.com/ges-report/mini-micro/export?date=2026-07-04" \
  -o GES-mini-micro-2026-07-04.xlsx

# PDF
curl -H "Authorization: Bearer $TOKEN" \
  "http://api.example.com/ges-report/mini-micro/export?date=2026-07-04&format=pdf" \
  -o GES-mini-micro-2026-07-04.pdf
```

## Ответ

**Excel:**

- `Content-Type: application/vnd.openxmlformats-officedocument.spreadsheetml.sheet`
- `Content-Disposition: attachment; filename="GES-mini-micro-YYYY-MM-DD.xlsx"`
- `Content-Length: <размер>`
- Тело: бинарный xlsx

**PDF:**

- `Content-Type: application/pdf`
- `Content-Disposition: attachment; filename="GES-mini-micro-YYYY-MM-DD.pdf"`
- `Content-Length: <размер>`
- Тело: бинарный pdf

## Ошибки

| HTTP | Причина |
| --- | --- |
| `400 Bad Request` | Отсутствует `date`, невалидный формат даты, неверный `format` (не `excel`/`pdf`) |
| `401 Unauthorized` | Нет/невалидный токен |
| `403 Forbidden` | Роль не `sc` и не `rais` |
| `404 Not Found` | Нет данных отчёта за дату |
| `500 Internal Server Error` | Ошибка БД, генерации Excel или конвертации PDF (нет `soffice`, ошибка LibreOffice) |

## Связанное

- [ges-export.md](ges-export.md) — основной production-экспорт `/ges-report/export`
- [ges-own-needs-export.md](ges-own-needs-export.md) — экспорт по СН/ХН
- [discharge-summary-api.md](discharge-summary-api.md) — пример blob-скачивания на фронте
- [ges-cascade-role.md](ges-cascade-role.md) — почему `cascade` получает 403
