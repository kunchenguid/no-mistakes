<h1 align="center"><code>git push no-mistakes</code></h1>
<p align="center">
  <a href="https://github.com/kunchenguid/no-mistakes/actions/workflows/release.yml"
    ><img
      alt="Release"
      src="https://img.shields.io/github/actions/workflow/status/kunchenguid/no-mistakes/release.yml?style=flat-square&label=release"
  /></a>
  <a href="https://img.shields.io/badge/platform-macOS%20%7C%20Linux%20%7C%20Windows-blue?style=flat-square"
    ><img
      alt="Platform"
      src="https://img.shields.io/badge/platform-macOS%20%7C%20Linux%20%7C%20Windows-blue?style=flat-square"
  /></a>
  <a href="https://x.com/kunchenguid"
    ><img
      alt="X"
      src="https://img.shields.io/badge/X-@kunchenguid-black?style=flat-square"
  /></a>
  <a href="https://discord.gg/Wsy2NpnZDu"
    ><img
      alt="Discord"
      src="https://img.shields.io/discord/1439901831038763092?style=flat-square&label=discord"
  /></a>
</p>

<p align="center">
  <a href="https://trendshift.io/repositories/27829?utm_source=repository-badge&amp;utm_medium=badge&amp;utm_campaign=badge-repository-27829" target="_blank" rel="noopener noreferrer"><img src="https://trendshift.io/api/badge/repositories/27829" alt="kunchenguid%2Fno-mistakes | Trendshift" width="250" height="55"/></a>
</p>

<h3 align="center">تخلّص من الشيفرة الرديئة. افتح طلبات سحب نظيفة.</h3>

<p align="center"><a href="README.md">English</a> · <strong><a href="README.ar.md">العربية</a></strong> · <a href="README.de.md">Deutsch</a> · <a href="README.es.md">Español</a> · <a href="README.fr.md">Français</a> · <a href="README.ja.md">日本語</a> · <a href="README.ko.md">한국어</a><br>
<a href="README.pt-BR.md">Português (Brasil)</a> · <a href="README.ru.md">Русский</a> · <a href="README.vi.md">Tiếng Việt</a> · <a href="README.zh-CN.md">简体中文</a> · <a href="README.zh-Hant.md">繁體中文</a></p>

<p align="center">
  <img src="https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/demo.gif" alt="عرض توضيحي لـ no-mistakes" width="800" />
</p>

<div dir="rtl">

## التثبيت

<div dir="ltr">

```sh
curl -fsSL https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/docs/install.sh | sh
```

</div>

[التثبيت على Windows أو باستخدام Go أو Nix أو من الشيفرة المصدرية](https://kunchenguid.github.io/no-mistakes/start-here/installation/)

بعد ذلك، نفّذ ما يلي في مستودعك:

انتقل أولاً إلى فرع الميزة الذي ثبّتّ تغييراتك عليه. استبدل `my-branch` أدناه باسم ذلك الفرع، وابقَ عليه عند تنفيذ الأوامر الثلاثة.

<div dir="ltr">

```sh
no-mistakes init                    # مرة واحدة لكل مستودع
git push no-mistakes my-branch      # بدلاً من git push origin
no-mistakes                         # تابع التنفيذ وقرّر كيف تتعامل مع النتائج
```

</div>

أو دع وكيلك يتولّى كل ذلك:

```text
ثبّت no-mistakes من الرابط https://github.com/kunchenguid/no-mistakes
ثم شغّل `no-mistakes init` في هذا المستودع،
ثم شغّل مهارة no-mistakes: /no-mistakes للتحقّق من فرعي الحالي.
```

## ما الذي تحصل عليه

ادفع إلى `no-mistakes` بدلاً من `origin`.
يخضع فرعك للمراجعة والاختبار والتوثيق وفحص جودة الشيفرة في شجرة عمل مستقلة. ولا يتحول إلى طلب سحب نظيف إلا بعد اجتياز جميع الفحوص.

يعمل مع Claude Code وCodex وGrok وRovo Dev وOpenCode وPi وCopilot وAntigravity، وكذلك مع Cursor أو Devin عبر `acpx`.

- **عملك يبقى كما هو**: يعمل مسار التحقق في شجرة عمل منفصلة لكي تواصل البرمجة.
- **تطبيق الإصلاحات الآمنة تلقائياً**: عندما يمسّ التغيير ما تقصده، ينتظر المسار قرارك بالموافقة أو الإصلاح أو التخطي.
- **إنشاء طلب السحب ومتابعته**: يدفع المسار الفرع، ويفتح طلب السحب، ويتابع التكامل المستمر، ويصلح حالات الفشل.
- **لا تُرسل تغييرات قبل اكتمال فحصها**: لا تصل التغييرات إلى المستودع البعيد إلا بعد اجتياز جميع الفحوص المحلية.

## ما الذي يستخدمه

يعمل مسار التحقق على حاسوبك، مستعيناً بوكيل البرمجة الخاص بك وحصّته المتاحة.
ترسل الإصدارات المنشورة إحصاءات استخدام مجهولة الهوية، ولا ترسل نصوص الطلبات أو فروق الشيفرة أو معاملات الأوامر. لإيقاف الإرسال، اضبط `NO_MISTAKES_TELEMETRY=0`.

إذا كانت خدمة الخلفية تعمل بالفعل، فطبّق الإعداد وأعد تشغيلها حسب [تعليمات القياس عن بُعد لكل نظام](https://kunchenguid.github.io/no-mistakes/reference/environment/#no_mistakes_telemetry).

## كيف يعمل

<div dir="ltr">

```
        فرعك
            │  git push no-mistakes
            ▼
   ┌────────────────────────────────────────────────┐
   │ شجرة عمل مؤقتة — عملك يبقى كما هو              │
   │ review → test → docs → lint → push → PR → CI   │
   └────────────────────────────────────────────────┘
            │  اجتياز جميع الفحوص
            ▼
        فتح طلب سحب نظيف نيابةً عنك
```

</div>

لا يُنشر إصلاح التكامل المستمر إلا إذا استند إلى النسخة التي راجعتها بالفعل. وإلا، يخضع للمراجعة من جديد.
[مسار التحقق كاملاً](https://kunchenguid.github.io/no-mistakes/)

## ثلاث طرق للتشغيل

- **`git push no-mistakes`**: ادفع فرعاً يحمل تغييرات مثبّتة إلى بوابة التحقق.
- **`no-mistakes`**: ترشدك واجهة في الطرفية من تغييراتك حتى دفع الفرع. ينفّذ `no-mistakes -y` ذلك دون طرح أسئلة.
- **`/no-mistakes <task>`**: ينجز وكيل البرمجة المهمة ثم يشغّل بوابة التحقق. يثبّت `no-mistakes init` المهارة.

إذا كنت تعمل على نسخة متفرعة، فأبقِ `origin` موجّهاً إلى المستودع الأصلي وشغّل `no-mistakes init --fork-url <your-fork-url>`.

## المساهمة

يشرح [CONTRIBUTING.md](CONTRIBUTING.md) سير العمل، ويسرد `Makefile` كل الأهداف.

يوضّح [الدليل المفصّل](docs/readme-details.md) مخرجات الإعداد وخيارات الموافقة وقواعد إصلاح التكامل المستمر وأوامر التطوير.

## سجلّ النجوم

<a href="https://www.star-history.com/?repos=kunchenguid%2Fno-mistakes&type=date&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
   <img alt="مخطط سجلّ النجوم" src="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
 </picture>
</a>

</div>
