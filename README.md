# tMate Server

run local mongodb:

```
mongod --config /opt/homebrew/etc/mongod.conf --fork
```

## Membership cards (Apple Wallet / Google Wallet)

Every member can get a digital membership card. In the client, open a member (data sheet) and click
**Apple Wallet** (downloads a `.pkpass`) or **Google Wallet** (opens the "Save to Google Wallet" page).
The first click issues a random card id (`XXXX-XXXX-XXXX`, stored in the `membership_card` collection).
The id never changes and is the only content of the QR code.

Endpoints (Bearer auth, `member_admin` ≥ read):

| Route | Result |
|---|---|
| `GET /api/v1/card/member/:id` | `{card_id?, apple_enabled, google_enabled}` (does not issue a card) |
| `GET /api/v1/card/member/:id/apple` | signed `.pkpass` file |
| `GET /api/v1/card/member/:id/google` | `{url}`, the Save to Google Wallet link |
| `GET /api/v1/card/logo.png` | public, logo that Google Wallet loads |

### Configuration

Copy `config/wallet/example.wallet.json` to `config/wallet/wallet.json` and put the credentials next to it
(everything in `config/wallet/` except the example is gitignored). In Docker, mount it under `/app/config/wallet`.
A wallet with `"enabled": false` hides its button.

#### Card content

Name and card id are always on the card. Further member columns go into `member_fields`, in display order:

```json
"member_fields": [
  {"field": "geburtsdatum", "label": "Geburtstag"},
  {"field": "trainingsgruppe"},
  {"field": "mitgliedsnummer", "label": "Mitglieds-Nr.", "front": false}
]
```

`field` is the column name in tMate, `label` is optional (default: the column's display name). At most 4
fields can be on the front of the Apple pass; `"front": false` puts a field on the back only. All fields are
on the back of the Apple pass and in the details of the Google pass. The config is read on every request,
so changes apply to the next downloaded card. Cards already in a wallet only change when they are
downloaded and added again.

#### Apple

1. developer.apple.com → Certificates, Identifiers & Profiles → Identifiers → **Pass Type IDs** → register
   e.g. `pass.de.schwimmteamerzgebirge.mitglied` → `pass_type_identifier`. Your Team ID (top right) →
   `team_identifier`.
2. Create a **Pass Type ID certificate** for it (upload a CSR from Keychain Access → Certificate Assistant),
   download the `.cer` and double-click it, then export certificate + key from Keychain as `pass.p12`.
3. Convert to PEM (the server only reads unencrypted PEM keys; keep the file private):
   ```sh
   openssl pkcs12 -in pass.p12 -clcerts -nokeys -out config/wallet/apple/pass.pem -legacy
   openssl pkcs12 -in pass.p12 -nocerts -noenc -out config/wallet/apple/pass.key -legacy
   ```
   (Drop `-legacy` if OpenSSL complains; it is needed for p12 files exported by older macOS versions.)
4. Download the Apple **WWDR G4** intermediate certificate (apple.com/certificateauthority →
   "Worldwide Developer Relations - G4") to `config/wallet/apple/AppleWWDRCAG4.cer`. DER or PEM both work.
5. Put the card images into `apple.images_dir` (e.g. `config/wallet/apple/images/`): `icon.png` (29×29,
   required, plus `@2x`/`@3x`) and `logo.png` (max. 160×50, plus `@2x`/`@3x`).

The pass certificate expires after about a year: renew it and replace `pass.pem`/`pass.key`. Passes that are
already in a wallet stay valid.

#### Google

1. Sign up at pay.google.com/business/console → Google Wallet API → note the **Issuer ID** → `issuer_id`.
2. In Google Cloud: enable the "Google Wallet API", create a **service account**, create a JSON key →
   `config/wallet/google/service-account.json`.
3. In the Wallet console, add the service account's e-mail under Users with access to the issuer.
4. `logo_url` must be a public https URL. The server serves the PNG from `google.logo_file` (e.g. a
   660×660 logo) at `/api/v1/card/logo.png`, so the production tMate URL works.
5. Until Google approves the issuer for publishing, only test accounts added in the console can save passes.
   Request publishing access in the console once the card looks right.

The pass class (`<issuer_id>.<class_suffix>`) is created automatically on the first save. Changing the
config later does not update cards that were already saved in Google Wallet.
