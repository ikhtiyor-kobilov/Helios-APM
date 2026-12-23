# Instrumentatsiya strategiyasi

HELIOSʼning oʻz agenti yoʻq: standart OpenTelemetry SDK yoki agenti ishlatiladi. OTLP yuborgan har
qanday ilova koʻrinadi, lekin bu “hamma til qoʻllab-quvvatlanadi” degani emas. Daraja quyidagicha.

| Til | Daraja | Kodga tegiladimi | Nima bilan sinalgan |
|---|---|---|---|
| Java | avtomatik (javaagent) | yoʻq | `practice/14-bugshop-java` |
| Python | avtomatik | yoʻq | `practice/01`, `03`, `13` |
| Node.js, TypeScript | avtomatik | yoʻq | `practice/02`, `04`, `13` |
| Go | qoʻlda (SDK) | ha | `practice/13-bugshop` |
| .NET, PHP, Ruby | avtomatik | yoʻq | faqat qoʻllanma (`docs/ulanish`), bu repoda ishlatib koʻrilmagan |
| Rust | qoʻlda | ha | faqat qoʻllanma |
| Kotlin, Scala | javaagent orqali kutiladi | — | sinalmagan |
| C, C++, Swift, Elixir, Erlang | OTLP qabul qilinadi | ha | qoʻllanma ham, sinov ham yoʻq |

Katalog: `internal/setup/catalogue.go`. Yangi til qoʻshish RCAʼga tegmaydi, chunki tergov tilni
emas, semantic conventions atributlarini oʻqiydi.

## Kod oʻzgarmasdan nima koʻrinadi

- Host va konteyner: CPU, throttling, xotira, disk, tarmoq (`deploy/agent/otel-agent.yaml`).
- Baza, kesh, broker va tashqi API: chaqiruvchining spanʼlaridan (`docs/ulanish/tizimlar.md`).
- URL mavjudligi va TLS muddati: `internal/synthetic`.

## Chegaralar

- Heap ichi, thread dump va deadlock graflari yigʻilmaydi. Bunday xatolar faqat ilova oʻzi istisno
  yoki log yozsa koʻrinadi.
- Paket yoʻqolishi, qayta yuborish va DNS kechikishi alohida oʻlchanmaydi. eBPF yoʻq (O8).
- Race condition telemetriya bilan ishonchli topilmaydi, buni HELIOS vaʼda qilmaydi.
- Agent yuklamasi bu repoda oʻlchanmagan.
