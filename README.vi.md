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

<h3 align="center">Loại bỏ mã cẩu thả. Mở PR sạch.</h3>

<p align="center"><a href="README.md">English</a> · <a href="README.ar.md">العربية</a> · <a href="README.de.md">Deutsch</a> · <a href="README.es.md">Español</a> · <a href="README.fr.md">Français</a> · <a href="README.ja.md">日本語</a> · <a href="README.ko.md">한국어</a><br>
<a href="README.pt-BR.md">Português (Brasil)</a> · <a href="README.ru.md">Русский</a> · <strong><a href="README.vi.md">Tiếng Việt</a></strong> · <a href="README.zh-CN.md">简体中文</a> · <a href="README.zh-Hant.md">繁體中文</a></p>

<p align="center">
  <img src="https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/demo.gif" alt="Bản trình diễn no-mistakes" width="800" />
</p>

## Cài đặt

```sh
curl -fsSL https://raw.githubusercontent.com/kunchenguid/no-mistakes/main/docs/install.sh | sh
```

[Windows, Go, Nix và mã nguồn](https://kunchenguid.github.io/no-mistakes/start-here/installation/)

Sau đó, trong kho mã của bạn:

Trước tiên, hãy chuyển sang nhánh làm việc đã commit thay đổi. Thay `my-branch` bên dưới bằng tên nhánh đó và giữ nguyên nhánh khi chạy cả ba lệnh.

```sh
no-mistakes init                    # mỗi kho mã chỉ cần chạy một lần
git push no-mistakes my-branch      # thay cho git push origin
no-mistakes                         # theo dõi và quyết định cách xử lý các vấn đề tìm thấy
```

Hoặc giao toàn bộ việc đó cho tác nhân của bạn:

```text
Hãy cài no-mistakes từ https://github.com/kunchenguid/no-mistakes,
chạy `no-mistakes init` trong kho mã này,
rồi kiểm tra nhánh hiện tại của tôi bằng /no-mistakes.
```

## Bạn được gì

Đẩy lên `no-mistakes` thay vì `origin`.
Nhánh của bạn được rà soát, kiểm thử, cập nhật tài liệu và kiểm tra lint trong cây làm việc riêng. Chỉ khi mọi kiểm tra đều đạt thì nhánh mới trở thành một pull request sạch.

Hoạt động với Claude Code, Codex, Grok, Rovo Dev, OpenCode, Pi, Copilot và Antigravity. Bạn cũng có thể dùng Cursor hoặc Devin qua `acpx`.

- **Công việc đang làm không bị xáo trộn**: quy trình chạy trong một cây làm việc riêng để bạn tiếp tục viết mã.
- **Tự động áp dụng bản sửa an toàn**: nếu có thay đổi ảnh hưởng đến ý định của bạn, quy trình sẽ chờ bạn phê duyệt, sửa hoặc bỏ qua.
- **Tạo và theo dõi pull request**: quy trình đẩy nhánh, mở PR, theo dõi CI và sửa lỗi.
- **Không đẩy thay đổi chưa kiểm tra xong**: thay đổi chỉ đến kho mã từ xa khi mọi kiểm tra cục bộ đều đạt.

## Công cụ sử dụng những gì

Quy trình chạy trên máy tính của bạn, dùng tác nhân lập trình của bạn và hạn mức của tác nhân đó.
Các bản phát hành gửi số lượt sử dụng ẩn danh, không bao giờ gửi câu lệnh cho tác nhân, bản khác biệt hay đối số dòng lệnh. Đặt `NO_MISTAKES_TELEMETRY=0` để tắt tính năng này.

Nếu daemon đang chạy, hãy áp dụng thiết lập và khởi động lại daemon theo [hướng dẫn cấu hình đo lường cho từng nền tảng](https://kunchenguid.github.io/no-mistakes/reference/environment/#no_mistakes_telemetry).

## Cách hoạt động

```
        nhánh của bạn
            │  git push no-mistakes
            ▼
   ┌────────────────────────────────────────────────┐
   │ cây làm việc tạm — công việc không bị xáo trộn │
   │ review → test → docs → lint → push → PR → CI   │
   └────────────────────────────────────────────────┘
            │  mọi kiểm tra đều đạt
            ▼
        tự động mở PR sạch cho bạn
```

Bản sửa CI chỉ được đẩy lên nếu dựa trên phiên bản bạn đã rà soát. Nếu không, bản sửa sẽ phải qua rà soát lại.
[Toàn bộ quy trình](https://kunchenguid.github.io/no-mistakes/)

## Ba cách khởi chạy

- **`git push no-mistakes`**: đẩy nhánh có thay đổi đã commit vào cổng kiểm tra.
- **`no-mistakes`**: giao diện terminal hướng dẫn bạn từ lúc có thay đổi đến khi đẩy nhánh. `no-mistakes -y` thực hiện mà không hỏi.
- **`/no-mistakes <task>`**: tác nhân lập trình hoàn thành nhiệm vụ rồi chạy cổng kiểm tra. `no-mistakes init` cài kỹ năng này.

Nếu dùng fork, hãy giữ `origin` trỏ tới kho mã gốc và chạy `no-mistakes init --fork-url <your-fork-url>`.

## Đóng góp

[CONTRIBUTING.md](CONTRIBUTING.md) mô tả quy trình đóng góp, còn `Makefile` liệt kê mọi đích dựng.

[Hướng dẫn chi tiết](docs/readme-details.md) trình bày kết quả thiết lập, các lựa chọn phê duyệt, quy tắc sửa CI và lệnh phát triển.

## Lịch sử sao

<a href="https://www.star-history.com/?repos=kunchenguid%2Fno-mistakes&type=date&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
   <img alt="Biểu đồ lịch sử sao" src="https://api.star-history.com/chart?repos=kunchenguid/no-mistakes&type=date&legend=top-left" />
 </picture>
</a>
