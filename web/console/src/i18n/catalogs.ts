import type { Catalog, Catalogs } from './i18n'

/*
 * The string catalogues.
 *
 * English is the base and is complete by definition; a key missing from
 * another catalogue falls back to it, so a partial translation degrades to a
 * usable screen rather than to a page of dotted key names.
 *
 * Keys are namespaced by where they are used (`nav.`, `shell.`, `glossary.`),
 * because the alternative — keying by the English sentence — makes every
 * copy-edit a translation change in three files.
 *
 * Plural keys carry their form as a suffix: `.one` / `.few` / `.many` /
 * `.other`. Russian uses all four minus `other`; Uzbek uses only `.other`,
 * which is a property of the language and not an unfinished translation.
 */

const en: Catalog = {
  'nav.services': 'Services',
  'nav.map': 'Service map',
  'nav.traces': 'Traces',
  'nav.logs': 'Logs',
  'nav.metrics': 'Metrics',
  'nav.profiles': 'Profiles',
  'nav.changes': 'Changes',
  'nav.alerts': 'Alerts',
  'nav.incidents': 'Incidents',
  'nav.slos': 'SLOs',
  'nav.setup': 'Quick setup',
  'nav.admin': 'Administration',
  'nav.note':
    'Root cause analysis sits on each service page. Quick setup issues an ingest key and says whether the first span arrived.',

  'shell.environment': 'Environment',
  'shell.environment.all': 'All',
  'shell.window': 'Window',
  'shell.refresh': 'Refresh',
  'shell.language': 'Language',
  'shell.live.connected': 'Live updates connected',
  'shell.live.disconnected': 'Live updates disconnected',
  'shell.api.reachable': 'API reachable',
  'shell.api.unreachable': 'API unreachable',
  'shell.updated': 'Time of the last successful load',
  'shell.signOut': 'Sign out',
  'shell.refreshing': 'Refreshing…',
  'shell.refreshNow': 'Refresh now',

  'common.retry': 'Try again',
  'common.loading': 'Loading',
  'common.close': 'Close',
  'common.search': 'Search',
  'common.learnMore': 'What does this mean?',

  'palette.title': 'Command palette',
  'palette.placeholder': 'Jump to a page, a service, or an incident',
  'palette.empty': 'Nothing matches that',
  'palette.section.pages': 'Pages',
  'palette.section.services': 'Services',
  'palette.section.actions': 'Actions',
  'palette.hint': 'Press {key} to open this from anywhere',

  'empty.services.title': 'No service has sent telemetry yet',
  'empty.services.hint':
    'Point an OpenTelemetry exporter at this collector and the first service appears here within a minute.',
  'empty.traces.title': 'No trace matches this window',
  'empty.traces.hint':
    'Widen the time range, or clear the service filter. A trace is stored for seven days.',
  'empty.incidents.title': 'No incident is open',
  'empty.incidents.hint':
    'An incident is opened by an alert rule, or by hand from a service that is misbehaving.',
  'empty.incidents.none': 'No incident has ever been opened here',
  'empty.slos.title': 'No objective is defined yet',
  'empty.slos.hint':
    'An objective turns a service into a promise: how often it must succeed, over how long.',

  'glossary.title': 'Glossary',
  'glossary.subtitle': 'The words this console uses precisely, in the order you meet them',
  'glossary.burnRate.term': 'Burn rate',
  'glossary.burnRate.short': 'How fast an objective is spending its error budget.',
  'glossary.burnRate.long':
    'A burn rate of 1 spends the whole budget exactly by the end of the window. 14 spends a 30-day budget in two days, which is why fast-burn alerts fire at that number.',
  'glossary.errorBudget.term': 'Error budget',
  'glossary.errorBudget.short': 'The failures an objective allows before it is broken.',
  'glossary.errorBudget.long':
    'A 99.9% objective over 30 days allows about 43 minutes of failure. The budget is what is left of that.',
  'glossary.rootCauseScore.term': 'Root-cause score',
  'glossary.rootCauseScore.short': 'Evidence out of 100 — never a probability.',
  'glossary.rootCauseScore.long':
    'Each term of the score is weighted evidence the engine could check: whether the component failed first, whether a dependency path exists, whether failing traces contain it. A term nothing could judge leaves the denominator instead of scoring zero.',
  'glossary.firstBadEvent.term': 'First bad event',
  'glossary.firstBadEvent.short': 'The earliest failure with nothing upstream of it.',
  'glossary.firstBadEvent.long':
    'It is chosen by time and by dependency direction, not by severity: the loudest alarm is usually the furthest downstream.',
  'glossary.blastRadius.term': 'Blast radius',
  'glossary.blastRadius.short': 'Everything the incident measurably touched.',
  'glossary.blastRadius.long':
    'Services, endpoints, dependencies and requests counted from the traces in the window — not an estimate of who might have noticed.',
  'glossary.hotspot.term': 'Hotspot',
  'glossary.hotspot.short': 'A source location the runtime is paying for.',
  'glossary.hotspot.long':
    'Scored from the share of errors, of latency and of executions at that line, plus how recently it changed. Every term is shown with the score.',
  'glossary.p99.term': 'p99',
  'glossary.p99.short': 'The duration 99 requests in 100 came in under.',
  'glossary.p99.long':
    'It is not an average and not a worst case. Watching it rather than the mean is what surfaces the slow tail that users actually complain about.',
  'glossary.sampling.term': 'Tail sampling',
  'glossary.sampling.short': 'Deciding what to keep after the trace finished.',
  'glossary.sampling.long':
    'Keeping every failed and every slow trace, and a fraction of the rest, is what keeps storage bounded without losing the traces anybody looks at.',

  'tour.title': 'A short tour',
  'tour.skip': 'Skip',
  'tour.next': 'Next',
  'tour.done': 'Done',
  'tour.step.services.title': 'Start with the services',
  'tour.step.services.body':
    'Every service that has sent telemetry, with its rate, its errors and its latency over the window in the top bar.',
  'tour.step.window.title': 'One window, every page',
  'tour.step.window.body':
    'The time range and environment stay with you as you move around, so a question you are asking survives a change of view.',
  'tour.step.incidents.title': 'Incidents explain themselves',
  'tour.step.incidents.body':
    'An investigated incident carries its root cause, the evidence behind it, how far it spread, and the code the failures came from.',
  'tour.step.setup.title': 'Connect the next thing',
  'tour.step.setup.body':
    'Quick setup checks the twelve things an installation needs and tells you which one is missing.',

  'views.title': 'Saved views',
  'views.save': 'Save this view',
  'views.name': 'Name',
  'views.empty': 'No saved view yet. Save the filters you keep retyping.',
  'views.delete': 'Delete',
  'views.count.one': '{count} saved view',
  'views.count.other': '{count} saved views',
}

const uz: Catalog = {
  'nav.services': 'Xizmatlar',
  'nav.map': 'Xizmatlar xaritasi',
  'nav.traces': 'Trace’lar',
  'nav.logs': 'Loglar',
  'nav.metrics': 'Metrikalar',
  'nav.profiles': 'Profillar',
  'nav.changes': 'O‘zgarishlar',
  'nav.alerts': 'Ogohlantirishlar',
  'nav.incidents': 'Insidentlar',
  'nav.slos': 'SLO’lar',
  'nav.setup': 'Tez sozlash',
  'nav.admin': 'Boshqaruv',
  'nav.note':
    'Ildiz sabab tahlili har bir xizmat sahifasida. Tez sozlash ingest kalitini beradi va birinchi span kelgan-kelmaganini aytadi.',

  'shell.environment': 'Muhit',
  'shell.environment.all': 'Barchasi',
  'shell.window': 'Oyna',
  'shell.refresh': 'Yangilash',
  'shell.language': 'Til',
  'shell.live.connected': 'Jonli yangilanish ulangan',
  'shell.live.disconnected': 'Jonli yangilanish uzilgan',
  'shell.api.reachable': 'API mavjud',
  'shell.api.unreachable': 'API javob bermayapti',
  'shell.updated': 'Oxirgi muvaffaqiyatli yuklanish vaqti',
  'shell.signOut': 'Chiqish',
  'shell.refreshing': 'Yangilanmoqda…',
  'shell.refreshNow': 'Hozir yangilash',

  'common.retry': 'Qayta urinish',
  'common.loading': 'Yuklanmoqda',
  'common.close': 'Yopish',
  'common.search': 'Qidirish',
  'common.learnMore': 'Bu nimani anglatadi?',

  'palette.title': 'Buyruqlar paneli',
  'palette.placeholder': 'Sahifa, xizmat yoki insidentga o‘tish',
  'palette.empty': 'Mos keladigani yo‘q',
  'palette.section.pages': 'Sahifalar',
  'palette.section.services': 'Xizmatlar',
  'palette.section.actions': 'Amallar',
  'palette.hint': 'Istalgan joydan ochish uchun {key} bosing',

  'empty.services.title': 'Hali birorta xizmat telemetriya yubormagan',
  'empty.services.hint':
    'OpenTelemetry eksportyorini shu kollektorga yo‘naltiring — birinchi xizmat bir daqiqa ichida shu yerda paydo bo‘ladi.',
  'empty.traces.title': 'Bu oynada mos trace yo‘q',
  'empty.traces.hint':
    'Vaqt oralig‘ini kengaytiring yoki xizmat filtrini olib tashlang. Trace yetti kun saqlanadi.',
  'empty.incidents.title': 'Ochiq insident yo‘q',
  'empty.incidents.hint':
    'Insident ogohlantirish qoidasi orqali yoki xizmat noto‘g‘ri ishlayotganda qo‘lda ochiladi.',
  'empty.incidents.none': 'Bu yerda hali birorta insident ochilmagan',
  'empty.slos.title': 'Hali maqsad belgilanmagan',
  'empty.slos.hint':
    'Maqsad xizmatni va’daga aylantiradi: qanchalik tez-tez va qancha muddat davomida muvaffaqiyatli ishlashi kerak.',

  'glossary.title': 'Lug‘at',
  'glossary.subtitle': 'Bu konsol aniq ma’noda ishlatadigan so‘zlar — siz ularni uchratish tartibida',
  'glossary.burnRate.term': 'Sarflash tezligi',
  'glossary.burnRate.short': 'Maqsad xato byudjetini qanchalik tez sarflayotgani.',
  'glossary.burnRate.long':
    '1 tezlik byudjetni aynan oyna oxirida tugatadi. 14 esa 30 kunlik byudjetni ikki kunda tugatadi — shuning uchun tez sarflash ogohlantirishlari shu qiymatda ishga tushadi.',
  'glossary.errorBudget.term': 'Xato byudjeti',
  'glossary.errorBudget.short': 'Maqsad buzilgunga qadar ruxsat etilgan xatolar.',
  'glossary.errorBudget.long':
    '30 kunda 99,9% maqsadi taxminan 43 daqiqa nosozlikka ruxsat beradi. Byudjet — shundan qolgani.',
  'glossary.rootCauseScore.term': 'Ildiz sabab bahosi',
  'glossary.rootCauseScore.short': '100 dan dalil — hech qachon ehtimollik emas.',
  'glossary.rootCauseScore.long':
    'Bahoning har bir qismi dvigatel tekshira olgan dalil: komponent birinchi ishdan chiqqanmi, bog‘liqlik yo‘li bormi, nosoz trace’lar uni o‘z ichiga oladimi. Baholab bo‘lmaydigan qism nolga emas, maxrajdan chiqariladi.',
  'glossary.firstBadEvent.term': 'Birinchi yomon hodisa',
  'glossary.firstBadEvent.short': 'Yuqorisida hech nima bo‘lmagan eng erta nosozlik.',
  'glossary.firstBadEvent.long':
    'U vaqt va bog‘liqlik yo‘nalishi bo‘yicha tanlanadi, jiddiylik bo‘yicha emas: eng baland signal odatda eng oxirgi bo‘g‘inda bo‘ladi.',
  'glossary.blastRadius.term': 'Ta’sir doirasi',
  'glossary.blastRadius.short': 'Insident o‘lchab bo‘ladigan darajada tegib o‘tgan hamma narsa.',
  'glossary.blastRadius.long':
    'Oynadagi trace’lardan sanalgan xizmatlar, endpoint’lar, bog‘liqliklar va so‘rovlar — kim sezgan bo‘lishi mumkinligi haqidagi taxmin emas.',
  'glossary.hotspot.term': 'Qaynoq nuqta',
  'glossary.hotspot.short': 'Ish vaqti haq to‘layotgan manba kodi joyi.',
  'glossary.hotspot.long':
    'Shu qatordagi xatolar, kechikish va bajarilishlar ulushi, ustiga qachon o‘zgargani bo‘yicha baholanadi. Har bir qism baho bilan birga ko‘rsatiladi.',
  'glossary.p99.term': 'p99',
  'glossary.p99.short': '100 so‘rovdan 99 tasi shu vaqtdan tez bajarilgan.',
  'glossary.p99.long':
    'Bu o‘rtacha ham, eng yomon holat ham emas. O‘rtacha o‘rniga shuni kuzatish foydalanuvchilar shikoyat qiladigan sekin dumni ko‘rsatadi.',
  'glossary.sampling.term': 'Dum bo‘yicha namuna olish',
  'glossary.sampling.short': 'Trace tugaganidan keyin nimani saqlashni hal qilish.',
  'glossary.sampling.long':
    'Har bir nosoz va sekin trace’ni, qolganidan bir ulushni saqlash — hech kim qaramaydigan narsani tashlab, xotirani chegarada ushlab turadi.',

  'tour.title': 'Qisqa sayohat',
  'tour.skip': 'O‘tkazib yuborish',
  'tour.next': 'Keyingisi',
  'tour.done': 'Tayyor',
  'tour.step.services.title': 'Xizmatlardan boshlang',
  'tour.step.services.body':
    'Telemetriya yuborgan har bir xizmat: yuqoridagi oynada tezligi, xatolari va kechikishi bilan.',
  'tour.step.window.title': 'Bitta oyna, barcha sahifalar',
  'tour.step.window.body':
    'Vaqt oralig‘i va muhit siz bilan birga ko‘chadi — savolingiz ko‘rinish almashganda yo‘qolmaydi.',
  'tour.step.incidents.title': 'Insidentlar o‘zini tushuntiradi',
  'tour.step.incidents.body':
    'Tekshirilgan insident ildiz sababi, dalillari, tarqalish doirasi va nosozlik kelib chiqqan kodni o‘zi bilan olib yuradi.',
  'tour.step.setup.title': 'Keyingisini ulang',
  'tour.step.setup.body':
    'Tez sozlash o‘rnatma uchun zarur o‘n ikki narsani tekshiradi va qaysi biri yetishmayotganini aytadi.',

  'views.title': 'Saqlangan ko‘rinishlar',
  'views.save': 'Bu ko‘rinishni saqlash',
  'views.name': 'Nomi',
  'views.empty': 'Hali saqlangan ko‘rinish yo‘q. Qayta-qayta teradigan filtrlaringizni saqlang.',
  'views.delete': 'O‘chirish',
  'views.count.other': '{count} ta saqlangan ko‘rinish',
}

const ru: Catalog = {
  'nav.services': 'Сервисы',
  'nav.map': 'Карта сервисов',
  'nav.traces': 'Трейсы',
  'nav.logs': 'Логи',
  'nav.metrics': 'Метрики',
  'nav.profiles': 'Профили',
  'nav.changes': 'Изменения',
  'nav.alerts': 'Оповещения',
  'nav.incidents': 'Инциденты',
  'nav.slos': 'SLO',
  'nav.setup': 'Быстрая настройка',
  'nav.admin': 'Администрирование',
  'nav.note':
    'Анализ первопричины находится на странице каждого сервиса. Быстрая настройка выдаёт ключ приёма и говорит, пришёл ли первый спан.',

  'shell.environment': 'Окружение',
  'shell.environment.all': 'Все',
  'shell.window': 'Окно',
  'shell.refresh': 'Обновление',
  'shell.language': 'Язык',
  'shell.live.connected': 'Живые обновления подключены',
  'shell.live.disconnected': 'Живые обновления отключены',
  'shell.api.reachable': 'API доступен',
  'shell.api.unreachable': 'API недоступен',
  'shell.updated': 'Время последней успешной загрузки',
  'shell.signOut': 'Выйти',
  'shell.refreshing': 'Обновление…',
  'shell.refreshNow': 'Обновить сейчас',

  'common.retry': 'Повторить',
  'common.loading': 'Загрузка',
  'common.close': 'Закрыть',
  'common.search': 'Поиск',
  'common.learnMore': 'Что это значит?',

  'palette.title': 'Командная палитра',
  'palette.placeholder': 'Перейти к странице, сервису или инциденту',
  'palette.empty': 'Ничего не найдено',
  'palette.section.pages': 'Страницы',
  'palette.section.services': 'Сервисы',
  'palette.section.actions': 'Действия',
  'palette.hint': 'Нажмите {key}, чтобы открыть из любого места',

  'empty.services.title': 'Ни один сервис ещё не прислал телеметрию',
  'empty.services.hint':
    'Направьте экспортер OpenTelemetry на этот коллектор — первый сервис появится здесь в течение минуты.',
  'empty.traces.title': 'В этом окне нет подходящих трейсов',
  'empty.traces.hint':
    'Расширьте временной диапазон или снимите фильтр по сервису. Трейс хранится семь дней.',
  'empty.incidents.title': 'Открытых инцидентов нет',
  'empty.incidents.hint':
    'Инцидент открывается правилом оповещения или вручную по сервису, который ведёт себя неправильно.',
  'empty.incidents.none': 'Здесь ещё ни разу не открывали инцидент',
  'empty.slos.title': 'Цель ещё не задана',
  'empty.slos.hint':
    'Цель превращает сервис в обещание: как часто он должен отвечать успешно и на каком горизонте.',

  'glossary.title': 'Глоссарий',
  'glossary.subtitle': 'Слова, которые эта консоль употребляет точно, в том порядке, в каком вы их встречаете',
  'glossary.burnRate.term': 'Скорость расхода',
  'glossary.burnRate.short': 'Как быстро цель тратит бюджет ошибок.',
  'glossary.burnRate.long':
    'Скорость 1 израсходует весь бюджет ровно к концу окна. 14 израсходует 30-дневный бюджет за два дня — поэтому оповещения о быстром расходе срабатывают на этом значении.',
  'glossary.errorBudget.term': 'Бюджет ошибок',
  'glossary.errorBudget.short': 'Сбои, которые цель допускает, пока не нарушена.',
  'glossary.errorBudget.long':
    'Цель 99,9% за 30 дней допускает около 43 минут сбоя. Бюджет — это то, что от них осталось.',
  'glossary.rootCauseScore.term': 'Оценка первопричины',
  'glossary.rootCauseScore.short': 'Доказательства из 100 — никогда не вероятность.',
  'glossary.rootCauseScore.long':
    'Каждый член оценки — взвешенное доказательство, которое движок смог проверить: отказал ли компонент первым, есть ли путь зависимости, встречается ли он в упавших трейсах. Член, который проверить нечем, покидает знаменатель, а не получает ноль.',
  'glossary.firstBadEvent.term': 'Первое плохое событие',
  'glossary.firstBadEvent.short': 'Самый ранний сбой, выше которого ничего нет.',
  'glossary.firstBadEvent.long':
    'Он выбирается по времени и направлению зависимостей, а не по серьёзности: самая громкая тревога обычно дальше всех вниз по потоку.',
  'glossary.blastRadius.term': 'Радиус поражения',
  'glossary.blastRadius.short': 'Всё, чего инцидент измеримо коснулся.',
  'glossary.blastRadius.long':
    'Сервисы, эндпоинты, зависимости и запросы, посчитанные по трейсам в окне, а не оценка того, кто мог заметить.',
  'glossary.hotspot.term': 'Горячая точка',
  'glossary.hotspot.short': 'Место в коде, за которое платит рантайм.',
  'glossary.hotspot.long':
    'Оценивается по доле ошибок, задержки и исполнений на этой строке плюс по тому, как недавно она менялась. Каждый член показан рядом с оценкой.',
  'glossary.p99.term': 'p99',
  'glossary.p99.short': 'Длительность, в которую уложились 99 запросов из 100.',
  'glossary.p99.long':
    'Это не среднее и не худший случай. Наблюдение за ним вместо среднего показывает медленный хвост, на который жалуются пользователи.',
  'glossary.sampling.term': 'Хвостовое сэмплирование',
  'glossary.sampling.short': 'Решение о том, что сохранить, после завершения трейса.',
  'glossary.sampling.long':
    'Сохранять каждый упавший и медленный трейс и долю остальных — так объём остаётся ограниченным, а нужные трейсы не теряются.',

  'tour.title': 'Короткий тур',
  'tour.skip': 'Пропустить',
  'tour.next': 'Дальше',
  'tour.done': 'Готово',
  'tour.step.services.title': 'Начните с сервисов',
  'tour.step.services.body':
    'Каждый сервис, приславший телеметрию, со своей нагрузкой, ошибками и задержкой за окно из верхней панели.',
  'tour.step.window.title': 'Одно окно на все страницы',
  'tour.step.window.body':
    'Диапазон времени и окружение переходят с вами между страницами, так что заданный вопрос не теряется при смене вида.',
  'tour.step.incidents.title': 'Инциденты объясняют себя сами',
  'tour.step.incidents.body':
    'Расследованный инцидент несёт первопричину, доказательства, радиус поражения и код, из которого пришли сбои.',
  'tour.step.setup.title': 'Подключите следующее',
  'tour.step.setup.body':
    'Быстрая настройка проверяет двенадцать вещей, нужных установке, и говорит, какой из них не хватает.',

  'views.title': 'Сохранённые виды',
  'views.save': 'Сохранить этот вид',
  'views.name': 'Название',
  'views.empty': 'Сохранённых видов пока нет. Сохраните фильтры, которые набираете снова и снова.',
  'views.delete': 'Удалить',
  'views.count.one': '{count} сохранённый вид',
  'views.count.few': '{count} сохранённых вида',
  'views.count.many': '{count} сохранённых видов',
}

export const catalogs: Catalogs = { en, uz, ru }
