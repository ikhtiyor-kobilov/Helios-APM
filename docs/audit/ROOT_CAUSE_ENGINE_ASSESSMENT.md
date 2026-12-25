# Ildiz sabab dvigateli

## Qanday ishlaydi

1. Birinchi yomon hodisa topiladi (`causal.FirstBad`), rad etilgan nomzodlar sababi bilan yoziladi.
2. Service graph boʻylab nomzodlar olinadi (`causal.BuildGraph`).
3. Har nomzod 9 mezon bilan baholanadi (`causal/score.go`): birinchi anomaliya 30, bevosita bogʻliqlik
   20, vaqt tartibi 20, trace dalili 15, xato tarqalishi, deploy, resurs toʻyinishi va taʼsir doirasi
   10 dan; raqobatchi dalil ayriladi. Ball bor mezonlar boʻyicha 0–100 ga keltiriladi.
4. Ishonch darajasi alohida beriladi (`investigate.Certainty`): aniq, ikki xil, dalil yetarli emas.

`/api/v1/rca` boshqa savolga javob beradi: “shu simptom qaysi pastki xizmat bilan birga oʻzgardi”.
U incident tergoviga kirmaydi.

## Talabga moslik

| §7 talabi | Holati |
|---|---|
| Raqobatlashuvchi farazlar | bor, saralangan nomzodlar |
| Tasdiqlovchi va qarshi dalil | bor, shu safar ajratildi (F6) |
| Yetishmagan telemetriya | bor, “oʻlchanmagan” guruhi |
| Ishonch asosi | bor; ball ehtimol emasligi aytiladi |
| Tarixga koʻra kalibrlash | **yoʻq** (O6) |
| Korrelyatsiya sabab deb aytilmaydi | bor; `8fdc1a71` dan alertda ham |
| Biznes taʼsiri | atribut sozlansa (`SIRIUS_BUSINESS_*`) |

## Oʻlchangan aniqlik

`TestAccuracy_TopOneTopThreeAndUncertainty`: 11 ssenariyda top-1 11/11, ishonch bilan xato 0.
Bu ssenariylar dvigatel bilan birga yozilgan, ogʻirliklar ham ular ustida tanlangan. Demak bu
regressiya himoyasi, haqiqiy muhitdagi aniqlik emas.

## Chegaralar

- Loglar dalil sifatida koʻrsatiladi, lekin ballga qoʻshilmaydi (`investigate/engine.go`).
- Tail sampling yoqilsa, trace dalili faqat saqlangan traceʼlardan olinadi.
- Span yubormaydigan komponent faqat uni chaqirgan tomondan koʻrinadi.
