# Ishlab chiqarish xavflari

Barcha topilmalar shu yerda. P0 topilmadi. P1 — asosiy kamchilik, P2 — muhim, P3 — sifat.

## Tuzatilgan

### F1 · P1

- **Joyi:** `internal/playbook/errors.go` `adviceRules`
- **Hozirgi xulqi:** Xato matnidan nosozlik turi aniqlanadi
- **Kamchilik:** TLS, toʻlgan disk, 429, circuit breaker, lock timeout va boshqalar tanilmas edi: 130 xabardan 53 tasi toʻgʻri
- **Yechim:** 12 yangi tur
- **Foyda:** Alert va incident toʻgʻri birinchi qadamni aytadi
- **Tekshiruv:** `TestFailureMessagesOfEveryRuntimeAreRecognised`, 132 xabar
- **Holati:** tuzatildi

### F2 · P1

- **Joyi:** `internal/playbook/plain.go` `mentions`
- **Hozirgi xulqi:** Matn ichidan kalit soʻz qidiriladi
- **Kamchilik:** `ModuleNotFoundError` ichida `enotfound` bor, shuning uchun DNS xatosi deb aytilar edi
- **Yechim:** Kalit soʻz soʻz boshidan boshlansin
- **Foyda:** Notoʻgʻri tashxis yoʻqoladi
- **Tekshiruv:** `TestAFileThatIsNotThereIsNotADNSFailure`
- **Holati:** tuzatildi

### F3 · P1

- **Joyi:** `internal/playbook/playbook.go` `Step`, `Playbook.Verify`
- **Hozirgi xulqi:** Playbook tuzatish qadamlarini beradi
- **Kamchilik:** Xavfi, yon taʼsiri, orqaga yoʻli va tekshirish usuli yoʻq edi
- **Yechim:** Har qadamga xavf, oʻrta va yuqorisiga ehtiyot chorasi va bekor qilish
- **Foyda:** Navbatchi xavfli buyruqni bilib turib bajaradi
- **Tekshiruv:** `TestEveryFixStatesItsRiskAndHowToTellItWorked`
- **Holati:** tuzatildi

### F4 · P1

- **Joyi:** `internal/incident/recovery.go` `PlanRecovery`, `Judge`
- **Hozirgi xulqi:** Incident “hal qilindi” deb qoʻlda belgilanadi
- **Kamchilik:** Tuzatish haqiqatan ish berganini hech narsa oʻlchamas edi
- **Yechim:** Tuzatishdan keyingi 30 daqiqani incidentdan oldingi soat bilan solishtirish
- **Foyda:** Yarim tuzatilgan nosozlik koʻrinadi
- **Tekshiruv:** `recovery_test.go`, API testi, jonli stackda 3 holat
- **Holati:** tuzatildi

### F5 · P1

- **Joyi:** `internal/source/source.go` `Repo.at`
- **Hozirgi xulqi:** Xato qatori atrofidagi kod koʻrsatiladi
- **Kamchilik:** Kod doim sozlamadagi branchʼdan olinar, ishlab turgan relizniki emasligi aytilmas edi
- **Yechim:** `ref` ichida `{version}`; aks holda konsolda ogohlantirish
- **Foyda:** Notoʻgʻri qatorga qarab vaqt ketmaydi
- **Tekshiruv:** `TestCodeIsReadAtTheReleaseThatFailed`, konsol testlari
- **Holati:** tuzatildi

### F6 · P2

- **Joyi:** `web/console/src/incident/InvestigationView.tsx` `sideOf`
- **Hozirgi xulqi:** 9 mezon bitta roʻyxatda edi
- **Kamchilik:** Qarshi dalil va oʻlchanmagan mezon ajralmas edi
- **Yechim:** Uch guruh: tasdiqlaydi, qarshi, oʻlchanmagan
- **Foyda:** Ishonch darajasi koʻrinadi
- **Tekshiruv:** `InvestigationView.test.tsx`
- **Holati:** tuzatildi

### F7 · P2

- **Joyi:** `internal/synthetic/synthetic.go` `Probe`
- **Hozirgi xulqi:** URL mavjudligi tekshiriladi
- **Kamchilik:** Sertifikat tugashi faqat tugagach bilinar edi
- **Yechim:** `cert_expires_at` va kunlar soni
- **Foyda:** Bir necha hafta oldin koʻrinadi
- **Tekshiruv:** `TestProbeReadsWhenTheCertificateExpires`
- **Holati:** tuzatildi

### F8 · P2

- **Joyi:** `docker-compose.yml` `x-sirius-hardening`
- **Hozirgi xulqi:** Faqat konsol qotirilgan edi
- **Kamchilik:** collector, api va migrate yoziladigan fayl tizimi va standart capabilityʼlar bilan ishlardi
- **Yechim:** read-only, `cap_drop: ALL`, `no-new-privileges`
- **Foyda:** Buzib kirilgan jarayonning imkoniyati kamayadi
- **Tekshiruv:** Deploydan keyin `docker inspect`, beshala konteyner sogʻlom
- **Holati:** tuzatildi

### F9 · P3

- **Joyi:** `internal/causal/firstbad.go` `RejectedPhrases`
- **Hozirgi xulqi:** Tergov sahifasi uch tilda
- **Kamchilik:** Bir necha gap inglizcha qolgan edi
- **Yechim:** Katalogga oʻtkazish
- **Foyda:** —
- **Tekshiruv:** `uzStyle.test.ts`
- **Holati:** tuzatildi

### F10 · P3

- **Joyi:** `docs/tizim.md`, `docs/operations.md`
- **Hozirgi xulqi:** Hujjatlar SLOʼni tasvirlardi
- **Kamchilik:** SLO 2026-11-07 da olib tashlangan
- **Yechim:** Boʻlimlarni olib tashlash
- **Foyda:** Hujjat kodga mos
- **Tekshiruv:** `internal/...` yoʻllari kodda borligi tekshirildi
- **Holati:** tuzatildi

## Ochiq

### O1 · P1

- **Joyi:** `internal/alerting/runner.go` (`breach.Unmeasured`), `internal/incident/tracker.go`
- **Hozirgi xulqi:** Alert sharti endi oʻlchanmasa, alert yopiladi. Xabar buni “tiklandi” demaydi
- **Kamchilik:** Xizmat butunlay jim boʻlsa, uning incidenti ham yopilardi
- **Tavsiya:** Oʻlchab boʻlmagan yakunda incidentni ochiq qoldirish
- **Foyda:** Toʻliq oʻchish “hal qilindi” boʻlib koʻrinmaydi
- **Tekshiruv:** `TestAnIncidentStaysOpenUntilAMeasurementShowsTheRecovery`, `TestIncidents_ARetiredServiceLeavesNoIncidentOpen`
- **Holati:** tuzatildi (2026-12-23). Incident sogʻlom oʻlchov kelganda yoki xizmat arxivlanganda oʻzi yopiladi

### O2 · P2

- **Joyi:** `user_totp.secret` (039), `notification_channels.config`
- **Hozirgi xulqi:** 2FA siri va kanal tokenlari PostgreSQLʼda ochiq matnda
- **Kamchilik:** Baza yoki backup nusxasi sirlarni beradi
- **Tavsiya:** Kalitni `.env` yoki faylda saqlab, AES-GCM bilan shifrlash
- **Foyda:** Backup oʻgʻirlansa sirlar chiqmaydi
- **Tekshiruv:** Shifrlash va kalit almashtirish testi
- **Holati:** tuzatildi (2026-12-25). `SIRIUS_SECRETS_KEY` berilsa, ikkalasi AES-256-GCM bilan shifrlanadi (`internal/secretbox`). Kalitni egasi yaratadi: `docs/operations.md`, “The secrets key”

### O3 · P2

- **Joyi:** `.env` `SIRIUS_BOOTSTRAP_PASSWORD`
- **Hozirgi xulqi:** Standart egasi paroli gitda ochiq
- **Kamchilik:** Almashtirilmasa, uni repo koʻrgan har kim biladi. Standart `SIRIUS_BIND_IP=127.0.0.1` buni yumshatadi
- **Tavsiya:** Birinchi ishga tushishda tasodifiy parol yaratib logga yozish
- **Foyda:** Xavfsiz standart holat
- **Tekshiruv:** Boʻsh baza bilan bootstrap testi
- **Holati:** yumshatildi (2026-12-25). Parol oʻzgarmaguncha API logida ogohlantirish, konsolda esa har sahifada eslatma turadi. Standart parol gitda qoladi: bitta buyruq bilan oʻrnatish shunga tayanadi

### O4 · P2

- **Joyi:** `.env` `SIRIUS_SESSION_COOKIE_SECURE=false`, `SIRIUS_INGEST_REQUIRE_KEY=false`
- **Hozirgi xulqi:** Standart holat ichki tarmoqqa moʻljallangan
- **Kamchilik:** Ochiq tarmoqda sessiya HTTPʼda ketadi va istalgan kishi telemetriya yubora oladi
- **Tavsiya:** Tashqariga chiqarganda TLS proxy va ikkala qiymat `true`
- **Foyda:** —
- **Tekshiruv:** `docs/operations.md` Security posture
- **Holati:** ochiq, sozlama ishi

### O5 · P2

- **Joyi:** `docker-compose.yml`
- **Hozirgi xulqi:** Bitta ClickHouse, bitta PostgreSQL, bitta host
- **Kamchilik:** Host oʻchsa SIRIUS ham oʻchadi. Ikki replika va 24 soatlik yuklama sinalmagan
- **Tavsiya:** Alohida hostda sinov
- **Foyda:** —
- **Tekshiruv:** `make soak`, ikki API replika
- **Holati:** ochiq, host kerak

### O6 · P2

- **Joyi:** `internal/causal/score.go` `DefaultWeights`, `internal/investigate/certainty.go`
- **Hozirgi xulqi:** Ball — dalil balli, ehtimol emas; shunday deb yozilgan
- **Kamchilik:** Ogʻirliklar haqiqiy incidentlarda tekshirilmagan: 11 ta yozib qoʻyilgan ssenariydan boshqa oʻlchov yoʻq
- **Tavsiya:** Yopilgan incidentda “sabab toʻgʻri topildimi” belgisini yigʻish
- **Foyda:** Aniqlik haqiqiy raqam boʻladi
- **Tekshiruv:** Belgilar boʻyicha top-1 hisoboti
- **Holati:** ochiq

### O7 · P2

- **Joyi:** `Dockerfile`, `.env` `*_IMAGE`, `.github/workflows/ci.yml`
- **Hozirgi xulqi:** Base imageʼlar va GitHub actionʼlar tag bilan olinadi
- **Kamchilik:** Digest va imzo yoʻq
- **Tavsiya:** Digest bilan qotirish, cosign imzosi
- **Foyda:** Taʼminot zanjiri tekshiriladi
- **Tekshiruv:** `make image-scan`, `make config-scan`, `make sbom`
- **Holati:** qisman (2026-12-25). CI imageʼlar va Helm chartʼni Trivy bilan tekshiradi, SBOM yaratadi, tokeni faqat oʻqiydi. Digest va imzo hali yoʻq

### O8 · P3

- **Joyi:** —
- **Hozirgi xulqi:** Tarmoq qatlami OTLP va hostmetrics orqali
- **Kamchilik:** Paket yoʻqolishi, qayta yuborish va DNS vaqti koʻrinmaydi
- **Tavsiya:** OpenTelemetry eBPF agentini `deploy/agent` ga ixtiyoriy qoʻshish
- **Foyda:** Kodsiz koʻrish
- **Tekshiruv:** Yuklamani oʻlchash
- **Holati:** ochiq

### O9 · P3

- **Joyi:** `scripts/e2e.py`, `internal/investigate`
- **Hozirgi xulqi:** E2E bitta incident yoʻlini tekshiradi
- **Kamchilik:** Haqiqiy nosozlik kiritib, aniqlash vaqti va notoʻgʻri signal ulushini oʻlchaydigan muhit yoʻq
- **Tavsiya:** `practice/` laboratoriyalari ustida oʻlchov
- **Foyda:** Precision va recall raqami
- **Tekshiruv:** —
- **Holati:** ochiq

### O10 · P3

- **Joyi:** `internal/synthetic`
- **Hozirgi xulqi:** Sertifikat muddati konsolda koʻrinadi
- **Kamchilik:** Unga alert yoʻq
- **Tavsiya:** Alert qayta ishlanayotganda yangi shart sifatida qoʻshish
- **Foyda:** Sahifaga kirmasdan bilinadi
- **Tekshiruv:** —
- **Holati:** ochiq

### O11 · P3

- **Joyi:** `sirius.slo_events_1m`, `slo_events_1h` (005, 016–018)
- **Hozirgi xulqi:** SLO olib tashlangan
- **Kamchilik:** Jadvallar har yozuvda toʻldiriladi, hech kim oʻqimaydi
- **Tavsiya:** Materialized viewʼlarni olib tashlash
- **Foyda:** Yozish yuklamasi biroz kamayadi
- **Tekshiruv:** Integratsiya testlari
- **Holati:** ochiq, SLO qaytmasligi aniq boʻlsa

### O12 · P2

- **Joyi:** `.env` `CLICKHOUSE_IMAGE`
- **Hozirgi xulqi:** `clickhouse-server:24.8-alpine`
- **Kamchilik:** Trivy imageʼda tuzatilgan, lekin olinmagan 27 ta HIGH/CRITICAL topdi (asosan `libcrypto3`, `busybox`)
- **Tavsiya:** Yangi LTSʼga oʻtish: avval backup, keyin nusxada migratsiya va integratsiya testlari
- **Foyda:** Xavfsizlik tuzatishlari keladi
- **Tekshiruv:** `make test-integration` yangi imageʼda
- **Holati:** ochiq, maʼlumotlar bazasi yangilanishi egasi ruxsati bilan
