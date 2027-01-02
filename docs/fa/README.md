<!-- translated from: 9f4040351ba3 -->
# DNSTM

[English](../../README.md)

<div dir="rtl">

برنامهٔ DNSTM (مخفف DNS Tunnel Manager) سرورهای تونل DNS را روی لینوکس راه‌اندازی و اجرا می‌کند. تونل DNS کانکشن‌ها را داخل پیام‌های DNS جابه‌جا می‌کند، برای شبکه‌هایی که تقریباً هیچ چیز دیگری از آن‌ها رد نمی‌شود.

همهٔ کارهای روی سرور را DNSTM انجام می‌دهد: برنامه‌های تونل را نصب می‌کند، کلیدها را می‌سازد، یک پروکسی و قانون‌های فایروال و سرویس‌های systemd را راه‌اندازی می‌کند. با یک دستور هم همهٔ این‌ها را آپدیت می‌کند. با منو یا با دستور از آن استفاده می‌کنید.

<a id="quick-start"></a>

## شروع سریع

با این مراحل یک تونل [VayDNS](https://github.com/net2share/vaydns#readme) با یک پروکسی SOCKS5 راه‌اندازی می‌کنید، که پیشنهاد ما برای تونل‌های جدید است. به یک سرور لینوکس با دسترسی root و پورت ۵۳ آزاد، و به یک دامنه نیاز دارید. جزئیات را در [پیش‌نیازها](#requirements) ببینید.

<a id="1-set-the-dns-records"></a>

### ۱. تنظیم رکوردهای DNS

در پنل شرکتی که دامنهٔ خود را از آن گرفته‌اید، این دو رکورد را اضافه کنید. به جای `203.0.113.2` آدرس سرور خودتان را بنویسید:

| نوع | نام | مقدار |
| --- | --- | --- |
| A | `ns.example.com` | `203.0.113.2` |
| NS | `t.example.com` | `ns.example.com` |

با این رکوردها، دامنهٔ تونل `t.example.com` است. یک نام کوتاه و خنثی مثل `t` انتخاب کنید: بعضی شبکه‌ها نام‌هایی را بلاک می‌کنند که به تونل یا VPN اشاره دارند، و بعضی دیگر فقط [نام‌های کوتاه](https://net2share.com/fa/dnstm/commands/#short-names) را عبور می‌دهند. اگر شرکتی که دامنه را از آن گرفته‌اید می‌تواند رکورد A را پشت پروکسی خودش بگذارد، مثل Cloudflare، این را برای `ns` خاموش کنید. برای `ns` رکورد AAAA اضافه نکنید، چون DNSTM فقط از طریق IPv4 جواب می‌دهد، مگر اینکه این را تغییر دهید. توضیح بیشتر دربارهٔ این رکوردها در بخش [زون DNS](https://net2share.com/fa/vaydns/dns-setup/#dns-zone) از مستندات VayDNS آمده است.

اگر شرکتی که سرور را از آن گرفته‌اید فایروال خودش را دارد، پورت ۵۳ را در آن برای UDP و TCP باز کنید.

<a id="2-install-dnstm-on-the-server"></a>

### ۲. نصب DNSTM روی سرور

این دستور یک بار می‌پرسد که ادامه بدهد یا نه. با `y` جواب بدهید.

```sh
curl -sSL https://raw.githubusercontent.com/net2share/dnstm/main/install.sh | sudo bash
```

اگر دانلودی ناموفق بود، دستور را دوباره اجرا کنید. اگر این بار بگوید که DNSTM از قبل نصب شده است، `sudo dnstm install` را اجرا کنید، که نصب را کامل می‌کند. سروری که به GitHub دسترسی ندارد، می‌تواند [برنامه‌ها را از یک سرور دیگر بگیرد](https://net2share.com/fa/dnstm/reverse/#2-install-dnstm-on-both-servers).

<a id="3-add-a-tunnel"></a>

### ۳. اضافه کردن تونل

در این دستور، `my-tunnel` اسمی است که خودتان انتخاب می‌کنید.

```sh
sudo dnstm tunnel add -t my-tunnel --transport vaydns --backend socks --domain t.example.com
```

یا `sudo dnstm` را اجرا کنید و در منو «Tunnels → Add» را انتخاب کنید.

<a id="4-get-the-link-for-clients"></a>

### ۴. گرفتن لینک برای کلاینت‌ها

```sh
sudo dnstm tunnel share -t my-tunnel --readable
```

هر چه کلاینت لازم دارد، در این لینک هست: کلید عمومی بعد از `pubkey=`‎، و یوزر و پسورد پروکسی بعد از `user=`‎ و `password=`‎. هر مقدار قبل از ‎`&`‎ بعدی تمام می‌شود، و پسورد قبل از ‎`#`‎.

**لینک را خصوصی نگه دارید.** هر کسی که آن را داشته باشد، می‌تواند از تونل استفاده کند.

<a id="5-connect-from-your-computer"></a>

### ۵. وصل شدن از کامپیوتر خودتان

برنامهٔ `vaydns-client` را برای سیستم خود از [صفحهٔ نسخه‌های VayDNS](https://github.com/net2share/vaydns/releases) دانلود کنید، مثلاً `vaydns-client-linux-amd64`. اسم فایل را به `vaydns-client` تغییر دهید، و با `chmod +x vaydns-client` آن را قابل اجرا کنید. برای ویندوز، [راه‌اندازی کلاینت](https://net2share.com/fa/dnstm/client/#2-download-the-client) را ببینید. برنامه را با کلید عمومی‌ای که در لینک هست اجرا کنید، و ترمینال را باز بگذارید:

```sh
./vaydns-client -udp 8.8.8.8:53 -pubkey PUBLIC_KEY -domain t.example.com -listen 127.0.0.1:7000
```

در یک ترمینال دوم، تونل را با یوزر و پسوردی که در لینک هست تست کنید:

```sh
curl --proxy socks5h://USER:PASSWORD@127.0.0.1:7000/ https://wtfismyip.com/text
```

این دستور آدرس سرور شما را نشان می‌دهد.

**برای مرورگر،** تونل به بک‌اند SSH نیاز دارد، چون مرورگرها نمی‌توانند به این پروکسی یوزر و پسورد بدهند: [تونل برای مرورگر](https://net2share.com/fa/dnstm/client/#a-tunnel-for-browsers) را ببینید. در [راه‌اندازی کلاینت](https://net2share.com/fa/dnstm/client/)، تونل‌های دیگر و ریزالورهای دیگر هم آمده‌اند، و اینکه اگر کار نکرد چه کار کنید.

<a id="what-dnstm-can-run"></a>

## با DNSTM چه چیزهایی می‌توانید اجرا کنید

هر تونل از یک **ترنسپورت**، یک **بک‌اند** و یک دامنه تشکیل می‌شود. ترنسپورت دیتا را داخل DNS جابه‌جا می‌کند. بک‌اند چیزی است که تونل به آن می‌رسد.

| ترنسپورت | توضیح |
| --- | --- |
| **VayDNS** | تونل DNS خود ما. برای تونل‌های جدید، این را پیشنهاد می‌کنیم. یک تونل می‌تواند [چند دامنه](https://net2share.com/fa/dnstm/configuration/#several-domains) داشته باشد، برای وقتی که یکی از آن‌ها بلاک شود |
| **DNSTT** | تونل DNS کلاسیک |
| **Slipstream** | یک تونل DNS با رمزنگاری TLS. کلاینت‌ها فقط می‌توانند از DNS ساده استفاده کنند |

| بک‌اند | توضیح | ترنسپورت‌ها |
| --- | --- | --- |
| **SOCKS** | پروکسی SOCKS5 داخلی، با پسوردی که خودکار ساخته می‌شود. این پروکسی به آدرس‌های روی خود سرور و آدرس‌های شبکه‌های خصوصی وصل نمی‌شود | همه |
| **SSH** | سرور SSH روی همین دستگاه، برای [یوزرهایی که فقط می‌توانند تونل باز کنند](https://net2share.com/fa/dnstm/commands/#ssh-tunnel-users). بهترین انتخاب برای مرورگرها | همه |
| **Shadowsocks** | یک پروکسی رمزنگاری‌شده | Slipstream |
| **Custom** | هر آدرس TCP دیگر، مثلاً پروکسی خودتان | همه |

<a id="one-tunnel-or-several"></a>

## یک تونل یا چند تونل

در **حالت تک‌تونل (single)**، که پیش‌فرض است، یک تونل فعال است و خودش روی پورت ۵۳ گوش می‌دهد:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../images/single-mode-dark.svg">
  <img src="../images/single-mode-light.svg" alt="حالت تک‌تونل: ریزالورهای DNS کوئری‌ها را به پورت ۵۳ سرور شما می‌فرستند، که تونل فعال روی آن گوش می‌دهد. تونل ترافیک را به بک‌اند خود می‌دهد، که به اینترنت وصل می‌شود.">
</picture>

در **حالت چندتونل (multi)**، چند تونل هم‌زمان اجرا می‌شوند، هر کدام با دامنه یا دامنه‌های خودش. یک روتر DNS روی پورت ۵۳ گوش می‌دهد و هر کوئری را به تونل درست می‌رساند:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../images/multi-mode-dark.svg">
  <img src="../images/multi-mode-light.svg" alt="حالت چندتونل: ریزالورهای DNS کوئری‌ها را به پورت ۵۳ سرور شما می‌فرستند، که روتر DNS روی آن گوش می‌دهد. روتر هر کوئری را به تونل همان دامنه می‌رساند. تونل‌ها روی 127.0.0.1 و از پورت ۵۳۱۰ به بعد گوش می‌دهند، و ترافیک را به بک‌اندهای خود می‌دهند، که به اینترنت وصل می‌شوند.">
</picture>

```sh
sudo dnstm router mode multi          # همهٔ تونل‌ها را هم‌زمان اجرا می‌کند
sudo dnstm router mode single         # برگشتن به یک تونل
sudo dnstm router switch -t TUNNEL    # در حالت تک‌تونل: تونل فعال را انتخاب می‌کند
```

**در حالت چندتونل، بهتر است هیچ دو تونلی دامنهٔ ثبت‌شدهٔ مشترک نداشته باشند:** از `t.example.com` و `t.example.net` استفاده کنید، نه از دو نام که هر دو به `example.com` ختم می‌شوند. در غیر این صورت، وقتی تونل‌ها پرترافیک هستند، ممکن است یک ریزالور بزرگ DNS به هیچ‌کدام از آن‌ها جواب ندهد، [حالت تک‌تونل و حالت چندتونل](https://net2share.com/fa/dnstm/commands/#single-mode-and-multi-mode) را ببینید.

<a id="a-server-on-a-restricted-network"></a>

## سروری که در یک شبکهٔ محدودشده است

چنین سروری می‌تواند به دو روش از اینترنت آزاد یک سرور دیگر استفاده کند:

- **تونل مستقیم،** برای بیشتر موارد: DNSTM را روی سروری راه‌اندازی کنید که دسترسی آزاد به اینترنت دارد، و کلاینت را روی سرور محدودشده اجرا کنید. دانلودها سریع‌اند و آپلودها کند.
- **[تونل ریورس](https://net2share.com/fa/dnstm/reverse/)،** برای آپلود سریع. ممکن است وقتی هم کمک کند که سرور محدودشده خودش به هیچ ریزالور DNS دسترسی ندارد، چون در تونل ریورس، این سرور فقط باید به کوئری‌ها جواب بدهد.

<a id="everyday-commands"></a>

## دستورهای روزمره

```sh
sudo dnstm                                # منو
sudo dnstm router status                  # چه چیزی در حال اجرا است، و چه چیزی نه
sudo dnstm tunnel list                    # همهٔ تونل‌ها
sudo dnstm tunnel status -t my-tunnel     # دامنه، کلید عمومی و تنظیمات یک تونل
sudo dnstm tunnel logs -t my-tunnel       # لاگ آن
sudo dnstm tunnel remove -t my-tunnel --force
sudo dnstm update                         # آیا چیز جدیدی هست؟
sudo dnstm update --force                 # آن را نصب می‌کند
sudo dnstm uninstall --force              # همهٔ تونل‌ها، کلیدها و سرویس‌ها را حذف می‌کند. یوزرهای تونل SSH می‌مانند
```

<a id="documentation"></a>

## مستندات

مستندات آخرین نسخه در وب‌سایت است. مستندات همین شاخه در [docs/fa/](../../docs) است.

| صفحه | چه چیزی در آن هست |
| --- | --- |
| [راه‌اندازی کلاینت](https://net2share.com/fa/dnstm/client/) | وصل شدن از کامپیوتر خودتان، با هر نوع تونل، و استفاده از آن در مرورگر |
| [دستورها و منو](https://net2share.com/fa/dnstm/commands/) | همهٔ دستورها و فلگ‌ها، و منو |
| [تنظیمات](https://net2share.com/fa/dnstm/configuration/) | تغییر تنظیمات، فایل تنظیمات، گواهی‌ها و کلیدها، پورت‌ها، فایروال |
| [تونل‌های ریورس](https://net2share.com/fa/dnstm/reverse/) | آپلود سریع از سروری که در یک شبکهٔ محدودشده است |
| [آپدیت](https://net2share.com/fa/dnstm/upgrading/) | وقتی آپدیت می‌کنید، چه کار کنید |

برای برنامه‌نویس‌ها: [معماری](https://net2share.com/fa/dnstm/architecture/)، [توسعه](https://net2share.com/fa/dnstm/development/)، [تست](https://net2share.com/fa/dnstm/testing/).

<a id="requirements"></a>

## پیش‌نیازها

- لینوکس با systemd، یکی از این‌ها: Debian یا Ubuntu یا RHEL یا CentOS یا Fedora
- دسترسی root
- پردازندهٔ amd64 یا arm64. روی 386 و armv7 (با VFPv3)، فقط VayDNS در دسترس است، چون برای بقیهٔ ترنسپورت‌ها برنامهٔ سرور وجود ندارد
- برای Slipstream، کتابخانهٔ glibc نسخهٔ 2.28 یا جدیدتر، مثل نسخه‌ای که در Debian 10 و Ubuntu 20.04 و RHEL 8 هست
- دامنه‌ای که بتوانید رکوردهای DNS آن را تغییر دهید
- پورت ۵۳ آزاد روی سرور، برای UDP و TCP. بخش [پورت‌ها](https://net2share.com/fa/dnstm/configuration/#ports) می‌گوید که اگر برنامهٔ دیگری آن را گرفته است، چه کار کنید
- برای تونل‌هایی با بک‌اند SSH، برنامهٔ OpenSSH نسخهٔ 8.2 یا جدیدتر

<a id="build-from-source"></a>

## ساختن از سورس

به Go 1.26 یا جدیدتر نیاز دارید.

```sh
git clone https://github.com/net2share/dnstm.git
cd dnstm
go build -o dnstm .
sudo ./dnstm install
```

<a id="license"></a>

## لایسنس

[MIT](../../LICENSE). لایسنس کتابخانه‌هایی که در برنامه به کار رفته‌اند، همراه هر نسخه در فایل `THIRD-PARTY.txt` منتشر می‌شود.

</div>
