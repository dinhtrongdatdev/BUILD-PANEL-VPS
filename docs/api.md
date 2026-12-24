# API từ xa của VPanel

API này cho một ứng dụng khác (ví dụ một SaaS) tự gắn tên miền của khách vào một website trên VPS. Panel phục vụ tên miền đó, xin chứng chỉ SSL Let's Encrypt và tự gia hạn.

- Địa chỉ gốc: `https://PANEL_HOST/papi/v1` (`PANEL_HOST` là địa chỉ bạn mở panel, gồm cả cổng, không kèm đường dẫn bí mật)
- Xác thực: header `Authorization: Bearer vpk_...`
- Dữ liệu gửi và nhận: JSON, mã hoá UTF-8
- Thời gian: số giây Unix; `0` nghĩa là chưa có

## Bắt đầu

1. **Tạo token**: trong panel mở Cài đặt → API cho ứng dụng → Tạo token. Chọn đúng website mà ứng dụng cần và điền IP máy chủ của ứng dụng để token lộ ra cũng khó bị dùng. Token chỉ hiện một lần.
2. **Lưu token ở máy chủ của ứng dụng**, trong biến môi trường `VPANEL_API_KEY`. Không đặt trong mã chạy ở trình duyệt hay app điện thoại, không đưa lên Git.
3. **Trỏ tên miền của khách về VPS trước**. Dùng Cloudflare for SaaS thì đợi Custom Hostname ở trạng thái active. Đường dẫn `/.well-known/acme-challenge/` của tên miền phải đến được VPS, vì Let's Encrypt kiểm tra qua đó.
4. **Gọi thêm tên miền**, rồi hỏi trạng thái cho đến khi `ssl` là `active`.

Gọi thử lần đầu:

```bash
export VPANEL_API_KEY='vpk_...'
curl -X POST https://PANEL_HOST/papi/v1/sites/ten-website/domains \
  -H "Authorization: Bearer $VPANEL_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"domain":"shop.khach.com"}'
```

`ten-website` là tên website trong trang Website của panel, không phải tên miền của nó.

Nếu panel đang dùng chứng chỉ tự ký, lệnh gọi sẽ báo lỗi chứng chỉ. Cách nên dùng: gắn cho panel một tên miền có SSL. Để thử nhanh, thêm `-k` vào `curl`; đừng tắt kiểm tra chứng chỉ trong ứng dụng chạy thật.

## Các lệnh gọi

### Thêm tên miền

`POST /papi/v1/sites/{site}/domains`

Gắn tên miền vào website và bắt đầu xin SSL. Gọi lại với tên miền đã có trên cùng website không làm thay đổi gì, nên thử lại là an toàn.

| Trường gửi lên | Kiểu | Ý nghĩa |
| --- | --- | --- |
| `domain` | chuỗi, bắt buộc | Một tên miền, ví dụ `shop.khach.com` |

Trả về `202` khi vừa thêm mới (`created` là `true`), `200` khi tên miền đã có sẵn trên website này (`created` là `false`).

```json
{
  "domain": "shop.khach.com",
  "site": "ten-website",
  "ssl": "pending",
  "error": "",
  "expires_at": 0,
  "renew_at": 0,
  "issuer": "",
  "test": false,
  "last_try": 0,
  "created_at": 1766500000,
  "added_by": "api:saas-production",
  "job": null,
  "created": true
}
```

### Xem trạng thái

`GET /papi/v1/sites/{site}/domains/{domain}`

Trả về `200` cùng các trường như trên, trừ `created`.

| Trường | Ý nghĩa |
| --- | --- |
| `ssl` | `pending`: đang xin chứng chỉ. `active`: HTTPS đã chạy. `failed`: lần xin gần nhất không được, xem `error` |
| `error` | Lý do lỗi gần nhất. Có thể khác rỗng khi `ssl` vẫn là `active`: gia hạn lỗi nhưng chứng chỉ cũ còn dùng được |
| `expires_at` | Lúc chứng chỉ hết hạn |
| `renew_at` | Lúc panel dự kiến gia hạn |
| `issuer` | Đơn vị cấp chứng chỉ |
| `test` | `true` nếu là chứng chỉ thử nghiệm, trình duyệt không tin |
| `last_try` | Lần xin chứng chỉ gần nhất |
| `created_at` | Lúc thêm tên miền |
| `added_by` | Ai đã thêm: `api:` và tên token, hoặc tài khoản panel |
| `job` | Việc xin chứng chỉ trong panel, có thể là `null`. Ứng dụng nên dựa vào `ssl`, không dựa vào trường này |

### Gỡ tên miền

`DELETE /papi/v1/sites/{site}/domains/{domain}`

Website thôi phục vụ tên miền và chứng chỉ của nó bị xoá. Trả về `200` với `{}`. Gỡ một tên miền không có trả về `404`; khi dọn dẹp có thể coi như đã gỡ xong.

### Đọc tài liệu này

`GET /papi/v1/docs` trả về tài liệu này dạng Markdown.

`GET /papi/v1/openapi.json` trả về mô tả OpenAPI 3.1, dùng được với Postman và công cụ sinh mã.

Hai địa chỉ này cũng cần token.

## Ví dụ mã

Thêm một tên miền, rồi hỏi mỗi 10 giây trong tối đa 5 phút.

```bash
#!/usr/bin/env bash
# Cần curl và jq
set -euo pipefail
base='https://PANEL_HOST/papi/v1/sites/ten-website/domains'
domain='shop.khach.com'
auth="Authorization: Bearer $VPANEL_API_KEY"

curl -sS --fail-with-body -X POST "$base" -H "$auth" \
  -H 'Content-Type: application/json' -d "{\"domain\":\"$domain\"}"

for _ in $(seq 30); do
  ssl=$(curl -sS --fail-with-body "$base/$domain" -H "$auth" | jq -r .ssl)
  echo "ssl: $ssl"
  [ "$ssl" = pending ] || break
  sleep 10
done
```

```js
// Node.js 18 trở lên
const BASE = 'https://PANEL_HOST/papi/v1/sites/ten-website/domains'

async function vpanel(method, path = '', body) {
  const res = await fetch(BASE + path, {
    method,
    headers: {
      Authorization: `Bearer ${process.env.VPANEL_API_KEY}`,
      ...(body && { 'Content-Type': 'application/json' }),
    },
    body: body && JSON.stringify(body),
  })
  const text = await res.text()
  let data = null
  try { data = JSON.parse(text) } catch {}
  if (!res.ok) {
    const err = new Error(data?.error?.message ?? `HTTP ${res.status}: ${text}`)
    err.status = res.status
    err.code = data?.error?.code
    throw err
  }
  return data
}

export async function addDomain(domain) {
  let d = await vpanel('POST', '', { domain })
  for (let i = 0; i < 30 && d.ssl === 'pending'; i++) {
    await new Promise((r) => setTimeout(r, 10_000))
    d = await vpanel('GET', '/' + encodeURIComponent(domain))
  }
  return d // d.ssl: active, failed (xem d.error) hoặc vẫn pending
}

export const removeDomain = (domain) => vpanel('DELETE', '/' + encodeURIComponent(domain))
```

```php
<?php
// PHP 8 trở lên, cần extension curl
const BASE = 'https://PANEL_HOST/papi/v1/sites/ten-website/domains';

function vpanel(string $method, string $path = '', ?array $body = null): array
{
    $headers = ['Authorization: Bearer ' . getenv('VPANEL_API_KEY')];
    $ch = curl_init(BASE . $path);
    if ($body !== null) {
        $headers[] = 'Content-Type: application/json';
        curl_setopt($ch, CURLOPT_POSTFIELDS, json_encode($body));
    }
    curl_setopt_array($ch, [
        CURLOPT_CUSTOMREQUEST => $method,
        CURLOPT_HTTPHEADER => $headers,
        CURLOPT_RETURNTRANSFER => true,
        CURLOPT_TIMEOUT => 30,
    ]);
    $text = curl_exec($ch);
    if ($text === false) {
        throw new RuntimeException(curl_error($ch));
    }
    $status = curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $data = json_decode($text, true);
    if ($status >= 400) {
        throw new RuntimeException($data['error']['message'] ?? "HTTP $status: $text", $status);
    }
    return $data;
}

function addDomain(string $domain): array
{
    $d = vpanel('POST', '', ['domain' => $domain]);
    for ($i = 0; $i < 30 && $d['ssl'] === 'pending'; $i++) {
        sleep(10);
        $d = vpanel('GET', '/' . rawurlencode($domain));
    }
    return $d; // $d['ssl']: active, failed (xem $d['error']) hoặc vẫn pending
}
```

```python
# Cần thư viện requests
import os
import time
from urllib.parse import quote

import requests

BASE = "https://PANEL_HOST/papi/v1/sites/ten-website/domains"


def vpanel(method, path="", body=None):
    r = requests.request(
        method,
        BASE + path,
        json=body,
        headers={"Authorization": f"Bearer {os.environ['VPANEL_API_KEY']}"},
        timeout=30,
    )
    if not r.ok:
        raise RuntimeError(f"HTTP {r.status_code}: {r.text}")
    return r.json()


def add_domain(domain):
    d = vpanel("POST", body={"domain": domain})
    for _ in range(30):
        if d["ssl"] != "pending":
            break
        time.sleep(10)
        d = vpanel("GET", "/" + quote(domain, safe=""))
    return d  # d["ssl"]: active, failed (xem d["error"]) hoặc vẫn pending
```

## Lỗi

Lỗi trả về ở dạng dưới đây. Ứng dụng nên xét theo `code`; `message` là câu tiếng Việt để người đọc và có thể thay đổi.

```json
{ "error": { "code": "conflict", "message": "Tên miền shop.khach.com đã thuộc website khác" } }
```

| HTTP | `code` | Nguyên nhân | Cách xử lý |
| --- | --- | --- | --- |
| 400 | `invalid` | Tên miền sai dạng, JSON sai hoặc có trường lạ, thiếu `Content-Type: application/json`, website đang dùng file nginx tự viết, hoặc đã đủ 5000 tên miền | Đọc `message` và sửa, không gọi lại y nguyên |
| 401 | `unauthorized` | Token sai hoặc đã thu hồi | Dừng lại và kiểm tra token: gọi sai nhiều lần thì IP bị khoá |
| 403 | `ip_not_allowed` | Gọi từ IP không có trong danh sách của token | Tạo token mới có IP này |
| 403 | `site_not_allowed` | Token không được dùng cho website này | Tạo token mới có website này |
| 404 | `not_found` | Không có website, tên miền khách hoặc endpoint này | Kiểm tra lại tên trong đường dẫn |
| 409 | `conflict` | Tên miền đã thuộc website khác, hoặc là tên miền chính của website này | Gỡ ở nơi đang dùng trước |
| 429 | `rate_limited` | Gọi quá nhanh | Đợi vài giây, mỗi lần đợi lâu hơn |
| 429 | `banned` | IP bị tạm khoá do sai token nhiều lần | Sửa token, rồi gỡ khoá trong trang Bảo mật hoặc đợi hết hạn |
| 5xx | `internal`, `unavailable` | Panel gặp sự cố hoặc đang khởi động lại | Thử lại sau, mỗi lần đợi lâu hơn |

**Nhận được `404 page not found` dạng chữ, không phải JSON:** request thiếu header `Authorization: Bearer vpk_...` hoặc header sai dạng. Panel cố ý trả lời như không có gì ở đó. Gọi như vậy nhiều lần cũng có thể khiến IP bị khoá.

**`ssl` là `failed`:** thường do tên miền chưa trỏ về VPS, hoặc `/.well-known/acme-challenge/` bị chuyển hướng hay chặn giữa đường. Sửa xong thì chờ, panel tự thử lại mỗi giờ. Cần ngay thì bấm xin lại SSL trong panel, hoặc gọi `DELETE` rồi `POST` lại; đừng lặp lại liên tục vì Let's Encrypt giới hạn số lần lỗi.

## Quy tắc và giới hạn

- Mỗi lần gọi thêm một tên miền. `khach.com` và `www.khach.com` là hai tên miền, cần gọi hai lần.
- Không nhận wildcard (`*.khach.com`), địa chỉ IP, cổng hay `https://`. Tên miền có dấu phải ở dạng `xn--`.
- Một tên miền chỉ thuộc một website. Mỗi website có tối đa 5000 tên miền khách.
- Tốc độ: trung bình 5 request/giây cho mỗi IP, gọi dồn được 30 request.
- API chỉ thêm, xem và gỡ từng tên miền. Không có lệnh liệt kê tên miền hay website, không có webhook, không điều khiển được phần khác của panel.
- Thu hồi token không gỡ các tên miền đã thêm.

## Dành cho công cụ AI

Khi viết mã gọi API này:

- Chỉ dùng các endpoint có trong tài liệu. Đừng tự đoán thêm endpoint, tham số hay webhook.
- Đọc token từ biến môi trường `VPANEL_API_KEY` ở phía máy chủ. Không ghi token vào mã, log hay câu trả lời, và không yêu cầu người dùng dán token vào khung chat.
- Hỏi người dùng tên website trong panel nếu chưa biết; API không liệt kê được.
- `POST` trả về trước khi có SSL. Lưu trạng thái `pending` rồi kiểm tra lại bằng tác vụ nền, đừng bắt khách đợi trong một request web.
- Hỏi trạng thái cách nhau ít nhất 10 giây. Quá 5 phút vẫn `pending` hoặc đã `failed` thì giãn ra vài phút đến một giờ một lần.
- Chỉ tự thử lại khi gặp lỗi mạng, `429 rate_limited` hoặc `5xx`. Với `401`, `403` và `banned` hãy dừng và báo người vận hành.
- Tên miền do khách nhập là dữ liệu chưa tin cậy: xác minh khách sở hữu tên miền trước khi gọi, và mã hoá URL khi đưa vào đường dẫn.
