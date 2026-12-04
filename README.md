# Smart Greenhouse · CentralServer
**Hệ thống:** Smart Greenhouse (Nhà màng thông minh)  
**Phiên bản API:** v1.0  
**Domain Server:** `handshake.huyn.site`  

## Luồng dữ liệu

| Nguồn | Luồng | Dữ liệu được lưu |
| --- | --- | --- |
| ESP8266 | Gửi JSON qua `/ws/sensors`. CentralServer lấy ID từ JWT, ghi theo lô và phát dữ liệu trực tiếp qua `/ws/dashboard`. | Các bản ghi trong `sensor_telemetry`. |
| ESP32 camera | Gửi JPEG qua `POST /api/v1/devices/image`. CentralServer gọi Flask qua Ngrok và thông báo dashboard sau khi lưu kết quả. | Kết quả mới nhất của mỗi camera trong `camera_image_analysis`, gồm chẩn đoán, độ tin cậy và ảnh đã đánh dấu. |
| Dashboard | Đọc danh sách từ `devices`, xem lịch sử và dữ liệu trực tiếp của từng thiết bị. Khu vực ảnh đọc kết quả theo ID camera độc lập với thiết bị đang chọn. | Dữ liệu lấy từ CentralServer. |

Dashboard đọc công khai. Gửi telemetry và ảnh cần JWT của thiết bị. Cấp JWT cần khóa quản trị riêng.

## Thời hạn lưu dữ liệu

MongoDB tự xóa bản ghi trong `sensor_telemetry` và `camera_image_analysis` sau 3 tháng theo lịch. Bản ghi mới có `expires_at` dạng BSON Date, tính từ lúc CentralServer ghi. Collection `devices` được giữ để các thiết bị đã đăng ký tiếp tục xuất hiện trên dashboard.

CentralServer tạo chỉ mục TTL và bổ sung `expires_at` cho bản ghi cũ khi khởi động. Với dữ liệu cũ, telemetry dùng `created_at` theo UTC và ảnh dùng `timestamp` theo giờ Việt Nam. Bản ghi thiếu ngày hoặc sai định dạng được giữ lại. MongoDB xóa bản ghi trong nền sau khi đến hạn.

## Cấu hình CentralServer

Dùng phiên bản Go ghi trong [go.mod](go.mod). Đặt biến trong môi trường chạy tiến trình hoặc trong phần **Environment** của dịch vụ Render.

| Biến | Giá trị |
| --- | --- |
| `PORT` | Cổng HTTP, mặc định `8080` khi chạy local. |
| `MONGO_URI` | Chuỗi kết nối MongoDB Atlas. |
| `MONGO_DB_NAME` | Tên database, thường là `iot`. |
| `JWT_SECRET` | Khóa ký và xác thực JWT thiết bị. |
| `DEVICE_REGISTRATION_KEY` | Khóa ngẫu nhiên riêng cho người cấp JWT. Route đăng ký trả `503` nếu biến này trống. |
| `AI_SERVER_URL` | URL HTTPS gốc của tunnel Ngrok. Để trống khi tắt phân tích ảnh. |

CentralServer đọc biến môi trường của tiến trình. Nếu lưu cấu hình trong `.env`, nạp các biến vào phiên shell trước khi chạy. Giữ bí mật ở môi trường chạy hoặc file cấu hình local được Git bỏ qua.

Từ thư mục CentralServer, chạy:

```powershell
go run ./cmd/server
```

Chạy kiểm tra bằng `go test ./...`. Bộ test ảnh dùng một HTTP server giả lập trên loopback.

## Đăng ký thiết bị và cấp JWT

Dùng ID riêng cho mỗi thiết bị. Giữ ID đang có trong `sensor_telemetry` khi cấp JWT cho node cảm biến để lịch sử cũ tiếp tục gắn với node. Camera của dự án dùng `esp32_cam_01`.

Gọi API từ PowerShell với khóa quản trị đã cấu hình trên CentralServer:

```powershell
$deviceId = Read-Host 'Device ID'
$registrationKey = Read-Host 'Device registration key' -AsSecureString
$credential = [System.Net.NetworkCredential]::new('', $registrationKey)
$result = Invoke-RestMethod -Method Post `
  -Uri 'https://handshake.huyn.site/api/v1/devices/register' `
  -Headers @{ Authorization = "Bearer $($credential.Password)" } `
  -ContentType 'application/json' `
  -Body (@{ device_id = $deviceId } | ConvertTo-Json -Compress)
$result.token
```

API lưu ID vào `devices._id` và trả `device_id` cùng `token`. Phản hồi là `201` khi tạo ID mới hoặc `200` khi cấp token cho ID đã có. JWT dùng HS256, có hạn 365 ngày. Cấp lại token vẫn giữ hiệu lực của token cũ đến ngày hết hạn. Nạp token trả về vào thiết bị tương ứng.

## ESP8266 · Gửi telemetry

Kết nối tới `wss://handshake.huyn.site/ws/sensors?token=DEVICE_JWT`. Firmware hỗ trợ đặt header cũng có thể gửi `Authorization: Bearer DEVICE_JWT` khi bắt tay WebSocket.

Mỗi bản đo là một WebSocket text frame JSON, tối đa 4 KiB.

```json
{
  "timestamp": "2026/12/02 08:30:00",
  "metrics": {
    "temperature": 27.5,
    "humidity": 78.4,
    "soil_moisture": 54.1,
    "lux": 9400,
    "co2_ppm": 420
  }
}
```

Các giá trị trong `metrics` là số. Nếu thiết bị gửi `timestamp` dạng RFC 3339 (ví dụ `2026-12-02T01:30:00Z`), server đổi sang giờ Việt Nam (UTC+7) và trả `2026/12/02 08:30:00` qua API và WebSocket. Với định dạng cũ `yyyy/mm/dd hh:mm:ss`, thiết bị cần gửi sẵn giờ Việt Nam vì server giữ nguyên chuỗi không có múi giờ. Có thể bỏ trường này để server dùng giờ nhận gói theo UTC+7. Trường `created_at` của bản ghi mới lưu kèm độ lệch `+07:00`. Thay đổi này áp dụng cho dữ liệu ghi mới. ID thiết bị lấy từ JWT. Firmware có thể dùng chức năng tự kết nối lại của thư viện WebSocket khi mất mạng.

## ESP32 camera · Gửi ảnh

Gửi ảnh JPEG dạng nhị phân tới `POST https://handshake.huyn.site/api/v1/devices/image` với header `Content-Type: image/jpeg` và `Authorization: Bearer DEVICE_JWT` của camera. Giới hạn ảnh gửi lên là 15 MiB.

CentralServer chuyển ảnh tới `POST /v1/predict/image` của Flask. Khi phân tích và lưu thành công, CentralServer trả JSON cho camera và phát sự kiện `image_analysis` qua WebSocket. Dashboard dùng sự kiện này để tải ảnh mới.

| Mã HTTP | Ý nghĩa |
| --- | --- |
| `200` | AI đã phân tích và CentralServer đã lưu kết quả. |
| `401` | JWT thiếu, sai hoặc hết hạn. |
| `413` | Ảnh vượt giới hạn gửi lên. |
| `502` | AI không truy cập được hoặc trả phản hồi không hợp lệ. |
| `503` | Chưa cấu hình AI hoặc không lưu được kết quả. |
| `504` | AI quá thời gian phản hồi. |

Khi demo, bật Flask và Ngrok trên máy chạy AI, kiểm tra `GET /health` qua tunnel rồi đặt `AI_SERVER_URL` trên Render. Flask dùng `JWT_SECRET_KEY` cùng giá trị với `JWT_SECRET` trên Render. Xem [repo AI Server](https://github.com/strbw/PBL4_ai_server).

### Kiểm tra lỗi 401 khi gửi ảnh

Xem log CentralServer trên Render ngay sau khi ESP32 gửi ảnh. Có thể đối chiếu `request_id` trong log với header phản hồi `X-Request-ID`.

| Log | Cần kiểm tra |
| --- | --- |
| `stage=central_auth status=401 reason=missing_token` hoặc `malformed_token` | Header `Authorization: Bearer <JWT>` trên ESP32. |
| `stage=central_auth status=401 reason=invalid_signature_or_algorithm` | Token có được CentralServer hiện tại ký bằng HS256 và `JWT_SECRET` đang dùng trên Render hay không. |
| `stage=central_auth status=401 reason=expired_token` | Cấp JWT mới cho `esp32_cam_01` rồi nạp lại vào camera. |
| `stage=ai_response upstream_status=401` | CentralServer đã chấp nhận JWT. Kiểm tra `JWT_SECRET_KEY` trên Flask có đúng bằng `JWT_SECRET` trên Render và khởi động lại Flask sau khi đổi biến. |

`DEVICE_REGISTRATION_KEY` chỉ dùng cho API cấp JWT. Camera gửi ảnh bằng JWT thiết bị đã được cấp. JWT, khóa và nội dung ảnh không xuất hiện trong log chẩn đoán xác thực.

### Theo dõi CentralServer trên Render

Trong **Logs**, tìm theo tiền tố hoặc trường `stage`:

| Log | Nội dung |
| --- | --- |
| `server stage=` | Nạp cấu hình, kết nối MongoDB, chuẩn bị index, cổng HTTP và kết quả dừng server. |
| `device_register`, `device_list`, `telemetry_history` | Cấp JWT, từ chối yêu cầu, truy vấn MongoDB hoặc lỗi gửi phản hồi. |
| `sensor_ws` | Xác thực, kết nối, ngắt kết nối và số gói đưa vào hàng đợi, sai JSON hoặc bị bỏ do hàng đợi đầy. `accepted` là số gói vào hàng đợi. |
| `telemetry_hub` | Số worker, lỗi ghi theo lô và số gói còn trong hàng đợi khi worker dừng. |
| `dashboard_ws` | Vòng đời kết nối, lỗi đọc/ghi và client bị ngắt vì hàng đợi gửi đầy. |
| `request_id=` | Các bước xử lý một lần gửi ảnh, từ xác thực qua gọi AI và lưu MongoDB đến trả phản hồi. |

## API đọc của dashboard

| Điểm truy cập | Kết quả |
| --- | --- |
| `GET /api/v1/devices` | Danh sách `device_id` từ MongoDB. |
| `GET /api/v1/telemetry/recent?device_id=esp8266&limit=60` | Lịch sử của một thiết bị, mới nhất trước. `device_id` bắt buộc, `limit` mặc định là 50. |
| `GET /api/v1/telemetry/recent?device_id=esp8266&range=1w` | Cửa sổ của biểu đồ. `range` nhận `1h`, `1d`, `1w` hoặc `1m` (30 ngày). API trả `from`, `to`, `bucket_seconds` và `readings` theo thứ tự thời gian. API trả thêm `total_readings` là tổng bản ghi trong khoảng. Đến 1.000 bản ghi, mỗi bản ghi là một điểm. Trên mức đó, API trả tối đa 1.000 điểm đại diện theo mật độ bản ghi. `bucket_seconds` được giữ để tương thích và để giao diện nhận biết khoảng trống. |
| `GET /api/v1/devices/esp32_cam_01/image/latest` | Ảnh và kết quả AI mới nhất của camera. Trả `204` nếu camera chưa có kết quả. |
| `WSS /ws/dashboard` | Bản đo trực tiếp và sự kiện có ảnh phân tích mới. Dashboard dùng ID thiết bị để lọc bản đo đang xem. |

Dashboard dùng các biến public sau trên Vercel hoặc trong `.env.local` khi chạy thử.

- `NEXT_PUBLIC_API_BASE_URL` mặc định là `https://handshake.huyn.site`.
- `NEXT_PUBLIC_WS_URL` mặc định là `wss://handshake.huyn.site/ws/dashboard`.
- `NEXT_PUBLIC_CAMERA_DEVICE_ID` mặc định là `esp32_cam_01`.

## Kiểm tra sau khi triển khai

Tạo monitor loại **HTTP(s)** trên UptimeRobot với URL `https://handshake.huyn.site/health`. Endpoint chấp nhận `GET` và `HEAD`, trả `200` khi CentralServer phản hồi. `GET` trả thêm JSON `{"status":"ok"}`. Endpoint kiểm tra tiến trình HTTP và không gọi MongoDB hoặc Flask.

1. Triển khai CentralServer lên Render rồi triển khai dashboard lên Vercel. Gọi `GET /api/v1/devices` để kiểm tra các ID đã được đăng ký.
2. Gửi telemetry từ ESP8266. Kiểm tra bản đo trực tiếp và lịch sử của đúng thiết bị trên dashboard.
3. Bật Flask/Ngrok, gửi một ảnh từ ESP32 rồi tải lại dashboard. Ảnh và chẩn đoán đã lưu vẫn xem được khi tắt Flask.
