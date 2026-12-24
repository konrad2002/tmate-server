# AGENTS.md — tmate-server

Go 1.24 / Gin / MongoDB driver v1 backend of tMate. Read the umbrella `../AGENTS.md` first (layout, auth,
permissions, env vars, commands). This file goes deeper into the server internals, above all the dynamic
member data model.

## Wiring

- `main.go` `init()` builds every repository → service → controller by hand. Services are **value types**
  copied into each other (`NewMemberService(mr, qs, fs, cs, hs)`), so they must stay stateless; all state
  lives in MongoDB or in the files under `config/`.
- MongoDB database `tmate`, collections: `member`, `field`, `query`, `user`, `history`, `course`, `form`
  (see `repository/*`).
- Config files are read on every call (no caching) via paths relative to the working dir: `config/…` and
  `assets/…`. **The Docker image only contains the binary and `assets/`** — `config/` (special fields,
  e-mail senders, wallet credentials) is mounted into `/app/config` at deploy time.

## Dynamic member data (the core concept)

A member is `model.Member{ id, data map[string]any, creator_id, created_at, modified_at }`. Everything a
user sees as a "column" lives in `data`, keyed by a **field name**. The available columns are documents in
the `field` collection (`model.Field`):

| Field property | Meaning |
|---|---|
| `name` | Key in `member.data`, used in queries as `data.<name>`. Lower snake case German (`vorname`, `attestdatum`). |
| `display_name` | Column label in the UI and the Excel header. |
| `type` | One of the `model.FieldType` values (see table below). |
| `data.options` | For `select`/`multi_select`: map **stored key → display label**. Members store the key. |
| `data.validator` | Exists in the model, currently unused everywhere. |
| `nullable` | Only stored and shown in the table-structure dialog, **not enforced**. |
| `position` | Column order. Field repo always sorts by `position`. |

### How each type is stored

`MemberService.convertDataTypes` runs on `AddMember`, `UpdateMember` and `POST /member/import` (nowhere
else) and coerces the incoming JSON values according to the field definitions:

| Type | Stored in Mongo as | Conversion / gotchas |
|---|---|---|
| `string`, `email`, `phone_number` | string | No conversion, no validation. |
| `number` | int | `misc.AnyToInt`: accepts int/int32/int64/float64 (floats are truncated). **A string like `"5"` is an error.** |
| `boolean` | bool | Unchecked type assertion `.(bool)`: a non-bool value **panics** (Gin recovers → 500). |
| `date` | BSON date (UTC midnight) | Value must be a string; `misc.ParseDate` accepts `2006-01-02`, `2006/01/02` and ISO 8601 variants. Read back it is `primitive.DateTime` and serialised to JSON as `2006-01-02T00:00:00Z`. |
| `select` | string (option key) | No check that the key exists in `options`. |
| `multi_select` | array of option keys | Read back as `primitive.A`. |
| `family` | int (family id = unix timestamp of family creation) | Shared by all members of one family; `0`/missing = no family. Set by `createOrAddFamily` via `?family_member_id=`. |
| `courses` | array of `model.CourseRegistration` `{id, course_id (ObjectID), registered_at}` | Converted via JSON round trip (`misc.ConvertTo`). Members of a course: query `data.<courses>.course_id`. |

Rules that follow from this:

- **Never assume Go types when reading `member.Data`.** Values decoded from Mongo into `map[string]any` are
  `int32`/`int64`, `primitive.DateTime`, `primitive.A`, `primitive.D` etc. Use type switches,
  `misc.AnyToInt` or the `, ok` assertion form. `ExportService` shows the expected decoded types.
- Keys in `data` that have no field definition are kept untouched (nothing is stripped).
- `UpdateMember` is a **`ReplaceOne` of the whole document**: the client must send the full member, any key
  it omits is deleted. Data that must survive member edits regardless of the client (e.g. wallet card ids)
  belongs in its own collection, not in `member`.
- Fields can only be **added** (`POST /field/`, needs `table_structure_management`). There is no update or
  delete endpoint and no migration logic: renaming a field means migrating `data.<name>` in every member and
  every reference listed below by hand.

### Where field names are referenced

A field name is a string reference in all of these places, so treat it as an identifier:

- `config/special_fields.json` → `model.SpecialFields` maps roles (first/last name, e-mail(s), family,
  attest date/required, courses, address parts) to field names. **Server code must look field names up
  here (`ConfigService.GetSpecialFields`) instead of hardcoding them.** For `family` there is also
  `FieldService.GetFirstFieldWithType(model.Family)`; both are used.
- Saved queries (`query` collection): `filter`, `projection`, `sort` contain `data.<name>`.
- Forms (`form` collection): `form_groups[].fields` lists field names; `defaults[]` are `{field, value}` with
  **string values** (see client AGENTS.md: they are not type-converted before saving).
- E-mail templates (`SendEmailFromTemplate`) are Go `html/template`s executed on `member.Data`, so they use
  `{{.vorname}}`. Dates render as raw `primitive.DateTime`.

### Adding a new field type

Touch all of: `model/field.go` (const + `GetAllFieldType`), `convertDataTypes`, `ExportService`
(Excel rendering), and on the client the `FieldType` enum plus every `@switch (field.type)` template (listed
in `tmate-client-web/AGENTS.md`).

## Queries

`model.Query` stores `filter`/`projection`/`sort` as `bson.D`. The client sends them as JSON arrays of
`{Key, Value}`; `misc.ConvertToBSOND` turns those back into `bson.D` and **converts every string that parses
as a date into a `time.Time`** (so a string condition that looks like a date becomes a date comparison).
`GetAllByQuery` ignores the projection for the member fetch (table editing needs all fields) but uses it to
pick which `fields` are returned.

## HTTP conventions

- Controllers: `RegisterRoutes(rg)` creates the group and adds `auth.HandlerFunc` with `router.Use(...)`.
  Routes registered **before** the `Use` call are public (only `GET /course/`).
- `c.Get("currentUser")` is only set for Bearer auth. `u.(dto.UserInfoDto)` on a Basic-auth request panics,
  so endpoints reachable with Basic auth must check `authType` first.
- `GET /field/` and `GET /config/…` only require a valid token, no permission.
- Errors: `c.IndentedJSON(status, gin.H{"message": ...})`. File downloads: set `Content-Disposition` and use
  `c.Data` (see `ExportController`).

## History

`HistoryService.LogMemberAction / LogQueryAction / LogFormAction / LogEMailAction`. Member writes currently
log `primitive.NilObjectID` as user (the user id is not passed down from the controllers yet).

## Membership cards (Apple / Google Wallet)

See `card/` and the "Membership cards" section in `README.md`. Summary:

- `membership_card` collection: `{_id, member_id (unique), card_id (unique), auth_token, content_hash,
  created_at, updated_at}`; `wallet_registration`: `{device_library_id, push_token, pass_type_identifier,
  card_id}`. A card id is
  generated once per member on the first download (`CardService.GetOrCreateCard`) and never changes. It is
  stored separately from `member` because of the `ReplaceOne` behaviour described above.
- Card id format: 12 random Crockford-base32 characters, shown as `XXXX-XXXX-XXXX`. The QR code contains
  exactly this string. It carries no personal data. `GET /card/scan/:cardId` (member read permission) looks
  the id up and returns `{card_id, member}` (400 not a card id, 404 unknown card). `card.NormalizeCardId`
  ignores case, spaces and dashes; the iOS app applies the same rules before it calls the endpoint. Scans
  are logged as `HistoryActionScanCard`.
- Apple: `card/apple.go` builds and signs the `.pkpass` (PKCS#7 detached signature over `manifest.json`).
  Google: `card/google.go` builds a signed "Save to Google Wallet" JWT for a Generic pass.
- Config: `config/wallet/wallet.json` (gitignored, example in `config/wallet/example.wallet.json`).
  **Nothing club specific is in the code or in `assets/`**: names, colours, logo text, images
  (`apple.images_dir`, `google.logo_file`) and the printed member columns all come from the config.
- Card content: name (special fields first/last name) and card id are always printed. Any further
  columns are listed in `member_fields` (`field` = column name, optional `label`, default the column's
  `display_name`; optional `front: false`). `CardService.formatFieldValue` formats them by column type
  (date `dd.mm.yyyy`, select/multi_select option labels, boolean Ja/Nein). An unknown column is an error.
- Apple updates: `apple.web_service_url` turns on Apple's pass update web service (`controller/
  wallet_controller.go`, public routes under `/api/v1/wallet/apple/v1/`, logic in
  `service/apple_wallet_service.go`). Each card has an `auth_token` and a `content_hash` of what its pass
  shows. `MemberController.updateMember` calls `CardService.MemberChanged` in a goroutine; if the hash
  changed, `updated_at` is set and every `wallet_registration` of the card gets an APNs push
  (`card/apns.go`, production gateway, pass certificate as client cert). Registrations whose token APNs
  rejects are deleted. New write paths that change printed member data should call `MemberChanged` too.
- Apple layout (`generic` style): logo + `logo_text`, name as primary field, **one** row with up to 4
  front member fields, QR code with the card id as `altText`, everything again on the back. Next to a square
  QR code iOS only shows one secondary/auxiliary row, and a header field truncates the logo text, so keep it
  that way. macOS cannot render a pass preview to an image: check layout changes on an iPhone.
