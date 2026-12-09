# Go–Rust szerződésparitási mátrix (protokoll 2 parancsok)

Ez a dokumentum nem új szerződés. A meglévő [`EVAL-CLI.md`](EVAL-CLI.md) ellenőrzési felületét teszi szisztematikussá: esetosztályonként
fut, újrafuttatható (`tools/parity/matrix.py`), és két dolgot mér külön:

1. **Egyezés:** a Go (`cic-primitive-eval`) és a Rust (`cic-primitive eval`) parancs ugyanazt mondja-e (kilépési kód, hibakód és oldal,
   `request_digest` megléte, siker esetén a teljes válasz: verdikt, mindkét digest).
2. **Specifikációs megfelelés:** ahol a dokumentum szavakkal kimondja az elvárt eredményt, mindkét program ahhoz van mérve (0. sor).
   Két egyformán hibás program egyezése nem PASS.

Futtatás: `GO_EVAL=<go bin> RS_EVAL="<rust bin> eval" python3 tools/parity/matrix.py [--json ki.json]`. Kilépési kód: 0, ha nincs
eltérés és nincs specifikációs hiba. A kérések determinisztikusak (`--seed`), a `--dump` JSON-sorokba írja őket (mutáció-újrajátszáshoz).

## Esetosztályok és mért eredmény (a vizsgált head: lásd az implementer-jelentést)

| # | Osztály (a kért kategória) | Mit generál | Esetek | Eltérés / spec-hiba |
|---|---|---|---|---|
| 0 | spec-elvárások (hibakód, kilépési kód, oldal, digest megléte) | az `EVAL-CLI.md` kimondott mondatai, mondatonként, mindkét programra | 98 | 0 |
| 1 | bemeneti szerkezet és típusok | hiányzó/ismétlődő/más kisbetűs/extra tag, minden tag minden típussal, terv-szerkezet, `keys` deklarációk üres/hiányzó listával | 155 | 0 |
| 2 | JSON és Unicode | üres/BOM/szemét/több dokumentum, érvénytelen UTF-8, vezérlőkarakterek, minden szóköz-fajta hat helyen, 29 sztring háromféle helyen, szurrogát- és escape-változatok | 195 | 0 |
| 3 | számábrázolás és határok | 37 literál érték- és kulcshelyen, egész kulcs, 2^53 határ, 4096 jegy, `1e400`, `-0` | 98 | 0 |
| 4 | útvonalak és szelektorok | 40 útvonalforma megfigyelésben, skalár-, gyűjtemény- és elemtervben; páros bejegyzések eltérő lefedettséggel | 237 | 0 |
| 5 | terv-validáció | 16 terv × 5 állapot (ismétlés, egymásba ágyazás, kulcsok, elemek, `numeric`) | 80 | 0 |
| 6 | verdikt és digest | skalár-rács (lefedettség × állapot × összehasonlítás), lista-rács (16 elemhalmaz × lefedettség × elem-lefedettség) | 366 | 0 |
| 7 | hibaprecedencia | 25 hiba összes párja és egyenként (kérés-dokumentum → számok → terv → megfigyelés → lefedettség → elemazonosság) | 368 | 0 |
| 8 | parancsszint | méretkorlát (4 MiB, +1 bájt), hiányzó/`null` `protocol`, beágyazás 50–5000 | 27 | 0 |
| 9 | szelektor-korpusz (r7 D8) | 12 kulcstípus × 26 szelektor-írásmód × 2 végződés (`$.l[{…}]` és `$.l[{…}].v`) megfigyelési útvonalként, mindkét oldalon egy elemmel | 624 | 0 |
| | **összesen** | | **2248** | **0** |

Az r6-ban talált S8–S10 eltéréseket a tulajdonos döntései zárták (a részletes döntési előterjesztés nem publikus): a tab minden JSON-szóköz helyén
olvasható; a közös mélységkorlát 256 konténerszint (a gyökér az 1., 255/256/257 pinelve); túlméretes kérésnél nincs `request_digest`;
hiányzó vagy `null` `protocol` `E_REQUEST_INVALID` (a Go-ban is: az r7 reviewer B2 leletére javítva); minden wire-struktúra objektumként olvasott, tömbalak `E_REQUEST_INVALID` (a Rust-ban is: B1); a kulcsdeklaráció érvényessége a listáktól függetlenül ellenőrzött (`E_PLAN_INVALID`);
S10: parancsszinten a kétszer megnevezett útvonal `E_REQUEST_INVALID`, a könyvtár `E_COVERAGE_CONTRADICTION`-t ad, ha a parancs nélkül hívják.
Mért: 2248 eset, 0 eltérés, 0 spec-hiba, mindkét program mind a 98 spec-elvárást teljesíti.

## Amit a mátrix **nem** vizsgál (még nem vizsgált felületek)

- **Protokoll 1** (csak Go): a mátrix Go–Rust összevetés; a protokoll 1-re Go-oldali korpusz (3700+ eset) csak a mutáció-újrajátszásban fut,
  nincs rá külön spec-táblázat.
- **Könyvtári API-k**: a `Compare` tartományon kívüli eltérése (dokumentált), a Rust `KeyKind::Other(String)` stb.: a parancson át nem érhetők el.
- **A válasz `message` szövege**: nem szerződés. A Go a hiányzó terv-tagot nem determinisztikusan nevezi meg (map-bejárási sorrend); a mátrix
  az üzenetet nem hasonlítja.
- **A válasz `engine` tagja** (`source`, `version`): identitás-metaadat, nem része a digesteknek; a `version` egyezését külön teszt őrzi.
- **A `read` parancs** és a YAML-olvasó: külön felület, külön differenciális kapu (`docs/WP3-ACCEPTANCE.md`).
- **Erőforrás-határok** a 4 MiB-nál és a 4096 jegynél túl: egy-egy esettel jelen vannak, nem sűrűn mintázottak.
- **Nem eldöntött spec-kérdések** (tulajdonosi döntés kell, nem javítás): a válasz `protocol` tagja olvashatatlan kérésnél (Go 1, Rust 2) nincs
  dokumentálva; a Go hiányzó terv-tagnál nem determinisztikus üzenetet ad (a kód azonos, az üzenet nem szerződés).
- **Mutációs ellenőrzés:** az r6 mutáns-besorolás részletes dokumentuma nem publikus. Itt csak a korlátja szerepel: a Rust 340 mutánsának nyers
  kimenete az r6 futásból nem maradt meg, a felbontás (312 elfogott, 3 túlélő, 1 azóta megölt tesztrés, 6 időtúllépés, 18 nem fordul) dokumentált, nem
  újramért; a védekező invariáns (`verdict_v2.rs:136`, Go `verdict/v2.go:48-55`) elérhetetlenségét kódolvasás és `grep` indokolja, nem futtatott
  bizonyítás. A mélységkorlát őrét (`cli/src/eval.rs`, a `nests_too_deep` hívása a `run`-ban) korábban tévesen **ekvivalens** mutánsnak írtuk le: az
  r7 reviewer ellenpéldája megcáfolta. Őr nélkül a `{"protocol":3,"x":[…300 szint…]}` kérés `E_PROTOCOL`-t (exit 2) kap a helyes `E_REQUEST_INVALID`
  (exit 3) helyett, mert a protokollszám ellenőrzése megelőzné az olvasó mélységkorlátját. A korábbi mérés csak protokoll 2 kéréssel készült, ezért nem látta.
  A közös vektor (`too-deep-and-another-protocol`, `too-deep-and-protocol-1`) és a mátrix spec-elvárása most rögzíti; az őr mutánsát a vektor megöli.
  Az újramérés a végleges, pusholt commiton a CI-ban és a helyi futásban készül, a commit-SHA-hoz kötve.

## Hogyan bővül

Új esetosztály a `cases()` függvényben, új szöveges elvárás a `spec_cases()` függvényben (a mondat forrásával). Egy eltérés nem hiba
önmagában: a dokumentum alapján dől el, melyik program téved, vagy hiányzik-e a döntés.

## A szelektor-korpusz (r7 D8)

A 624 eset a `tools/parity/matrix.py` `selector_corpus()` függvényéből jön, determinisztikusan, mag nélkül (nincs véletlen). Egy futás:
`GO_EVAL=… RS_EVAL="… eval" python3 tools/parity/matrix.py` (a 9. osztály). Az esetlista SHA-256-ja (`json.dumps(kérések, sort_keys=True)`) a
létrehozáskor: `e6ab1d47cfee66b082cc72f910fdba9a751837b969c8461f4b11e040af0abd76`; változása a korpusz változása.

**Két példány van, és nem ugyanaz.**

1. **Az eredeti r5 korpusz** (`fixtures/selector-fuzz/r5-fz.json`, SHA-256 `39a8bb65b534de39e6fe530a9b564615fd273a37760dd4828f1621f499193a43`): 624 **protokoll 1**
   kérés, szóról szóra a reviewer `fz.json`-ja, a Go r5-ös válaszosztályaival (`r5-go-answers.json`). Mivel a Rust parancs ma csak protokoll 2-t beszél
   (protokoll 1-re `E_PROTOCOL`), ezen a korpuszon Go–Rust differenciál **ezen a fejen nem futtatható**; a `tools/parity/replay_fz.py` csak a Go-t
   játssza újra, és a felvett válaszosztályokhoz méri: mért eredmény 624/624 azonos (24 `INCOMPLETE`, 600 `E_REQUEST_INVALID`). Ez regressziós
   horgony, nem paritás-bizonyíték.
2. **A protokoll 2 újraépítés** (a mátrix 9. osztálya): 12 kulcstípus × 26 írásmód × 2 végződés, szintén 624 eset, a mi választásunk (szóköz-,
   nagybetű-, hiányzó/felesleges/duplikált tag, csonka és dupla zárójel, aposztróf, idézőjel nélküli, előjeles és nullával kezdődő érték, soremelés és tab
   az értékben, farok). 604 különböző kérés. Ez az, amin a Go–Rust egyezés mérve van (0 eltérés). **Az eredeti 26 írásmód listáját nem ismerjük
   szó szerint** (a `fz.json` csak a kész kéréseket tartalmazza, a generátort nem), így a két korpusz tartalma nem azonos.
