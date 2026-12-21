# Smart Greenhouse · CentralServer
**Hệ thống:** Smart Greenhouse (Nhà màng thông minh)  
**Phiên bản API:** v1.0  
**Domain Server:** `handshake.huyn.site`  

This repository contains the Go backend for Smart Greenhouse. It receives live measurements from an ESP8266 and JPEGs from a separate ESP32 camera. It stores sensor history in MongoDB Atlas and sends camera images to a Flask AI service, then makes the latest diagnosis available to the web dashboard.

## Related Repositories

| Repository | Role |
| --- | --- |
| [smgh](https://github.com/HuyN2105/smgh) | TypeScript and Next.js dashboard on Vercel. It shows live measurements, historical charts, and interactive AI detections with zoomed images and disease details. |
| [PBL4_ai_server](https://github.com/strbw/PBL4_ai_server) | Flask image inference service used by the Go backend. |

See the [system architecture in the dashboard README](https://github.com/HuyN2105/smgh#architecture) for the complete path from the devices to the browser.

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
| `LOG_LEVEL` | Mặc định `info`. Đặt `debug` để xem thêm từng gói cảm biến, lô ghi MongoDB, lượt phát dữ liệu và frame WebSocket đã gửi. |

CentralServer đọc biến môi trường của tiến trình. Nếu lưu cấu hình trong `.env`, nạp các biến vào phiên shell trước khi chạy. Giữ bí mật ở môi trường chạy hoặc file cấu hình local được Git bỏ qua.

Từ thư mục CentralServer, chạy:

```powershell
go run ./cmd/server
```

Chạy kiểm tra bằng `go test ./...`. Bộ test ảnh dùng một HTTP server giả lập trên loopback.

## Điểm truy cập IoT và AI

| Bên gọi | Endpoint | Xác thực và dữ liệu gửi |
| --- | --- | --- |
| Người quản trị | `POST https://handshake.huyn.site/api/v1/devices/register` | Bearer `DEVICE_REGISTRATION_KEY`, JSON có `device_id`. |
| ESP8266 | `wss://handshake.huyn.site/ws/sensors` | JWT của node cảm biến khi bắt tay, sau đó gửi khung văn bản JSON. |
| ESP32 camera | `POST https://handshake.huyn.site/api/v1/devices/image` | Bearer JWT của camera, nội dung JPEG nhị phân. |
| CentralServer | `POST <AI_SERVER_URL>/v1/predict/image` | Chuyển tiếp JWT của camera và nội dung ảnh sang Flask. |
| Người vận hành AI | `GET <AI_SERVER_URL>/health` | Kiểm tra dịch vụ Flask qua tunnel. |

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

Khi bắt tay thành công, CentralServer trả HTTP `101 Switching Protocols`. Nếu JWT thiếu, sai hoặc hết hạn, server trả `401` trước khi mở WebSocket. Mỗi bản đo là một thông điệp văn bản JSON, tối đa 4 KiB. Server ghi telemetry theo lô và không gửi thông báo xác nhận cho từng bản đo. Kiểm tra dữ liệu đã lưu bằng `GET /api/v1/telemetry/recent?device_id=esp8266&limit=1`.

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

```http
POST /api/v1/devices/image HTTP/1.1
Host: handshake.huyn.site
Authorization: Bearer <JWT_cua_esp32_cam_01>
Content-Type: image/jpeg
```

Đặt byte của tệp JPEG trực tiếp trong HTTP body. Khi phân tích và lưu thành công, CentralServer trả JSON kết quả cho camera và phát sự kiện `image_analysis` kèm `device_id` qua `/ws/dashboard`. Dashboard nhận thông báo rồi gọi `GET /api/v1/devices/esp32_cam_01/image/latest` để lấy kết quả, ảnh tổng thể và ảnh cắt của các vùng phát hiện.

| Mã HTTP | Ý nghĩa |
| --- | --- |
| `200` | AI đã phân tích và CentralServer đã lưu kết quả. |
| `401` | JWT thiếu, sai hoặc hết hạn. |
| `400` hoặc mã `4xx` khác từ Flask | CentralServer chuyển mã trạng thái và nội dung nếu Flask trả JSON hợp lệ trong giới hạn phản hồi. |
| `413` | Ảnh vượt giới hạn gửi lên. |
| `502` | AI không truy cập được hoặc trả phản hồi không hợp lệ. |
| `503` | Chưa cấu hình AI hoặc không lưu được kết quả. |
| `504` | AI quá thời gian phản hồi. |

## AI Server · Nhận ảnh và trả kết quả

1. Bật Flask và mở tunnel Ngrok. Gọi `GET <AI_SERVER_URL>/health` để kiểm tra Flask qua tunnel.
2. Đặt `AI_SERVER_URL` trên Render bằng URL HTTPS gốc của tunnel, ví dụ `https://example.ngrok-free.dev`. CentralServer tự nối `/v1/predict/image`.
3. Đặt `JWT_SECRET_KEY` trên Flask cùng giá trị với `JWT_SECRET` trên CentralServer. Flask xác thực JWT HS256 của camera, đọc `device_id` trong payload và trả kết quả ngay trong phản hồi HTTP của yêu cầu phân tích.

CentralServer gọi `POST <AI_SERVER_URL>/v1/predict/image` với các header sau. HTTP body là byte JPEG từ camera. Thời gian chờ của HTTP client là 10 giây, và JSON phản hồi tối đa 8 MiB.

```http
Authorization: Bearer <JWT_cua_esp32_cam_01>
Content-Type: image/jpeg
ngrok-skip-browser-warning: true
```

Ví dụ cấu trúc phản hồi Flask với HTTP `200 OK`. Các trường ảnh Base64 chứa dữ liệu JPEG do Flask tạo.

```json
{
  "image_id": "esp32_cam_01_20261204_083000",
  "device_id": "esp32_cam_01",
  "timestamp": "2026-12-04 08:30:00",
  "status": "DISEASE_DETECTED",
  "message": "Phát hiện bệnh: Leaf_Septoria",
  "diseases": ["Leaf_Septoria"],
  "image_width": 640,
  "image_height": 480,
  "detections": [
    {
      "class_id": 4,
      "disease_name": "Leaf_Septoria",
      "confidence": 0.7215,
      "is_healthy": false,
      "bbox": [110, 95, 290, 260],
      "bbox_norm": [0.1719, 0.1979, 0.4531, 0.5417],
      "crop_image_base64": "<BASE64_JPEG_ANH_CAT>",
      "crop_bbox_norm": [0.13, 0.13, 0.87, 0.87],
      "disease_info": {
        "display_name_vi": "Bệnh đốm lá Septoria",
        "part": "Lá",
        "is_healthy": false,
        "severity": "Cảnh báo",
        "cause": "Nấm Septoria lycopersici",
        "symptoms": "Đốm nhỏ có viền nâu",
        "recommendation": "Tỉa bỏ lá già gần gốc"
      }
    }
  ],
  "bbox_image_base64": "<BASE64_JPEG>"
}
```

`status` có thể là `DISEASE_DETECTED`, `HEALTHY` hoặc `NO_OBJECT`. CentralServer yêu cầu `bbox_image_base64` khác rỗng ở phản hồi `200`. Khi lưu kết quả, CentralServer dùng `device_id` đã xác thực từ JWT làm khóa camera. [Kho mã AI Server](https://github.com/strbw/PBL4_ai_server)

`image_width`, `image_height`, `bbox_norm`, `crop_image_base64`, `crop_bbox_norm` và `disease_info` là các trường tùy chọn. CentralServer lưu chúng cùng kết quả trong MongoDB và trả lại qua REST. Tọa độ chuẩn hóa theo thứ tự `[x1, y1, x2, y2]` nằm trong khoảng từ 0 đến 1. Với bản ghi cũ chỉ có `bbox` và `bbox_image_base64`, dashboard tự cắt vùng phát hiện từ ảnh tổng thể.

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

CentralServer ghi log có cấu trúc ra stdout. `msg` mô tả sự kiện bằng tiếng Việt. Trên Render hoặc trang `/log-stream`, tìm theo `event` để lọc theo luồng và `stage` để lọc theo bước xử lý. Dùng `request_id` để đối chiếu với header `X-Request-ID`, và `connection_id` để theo dõi từng phiên WebSocket.

Ví dụ, khi Central Server chấp nhận JWT của camera nhưng AI Server từ chối:

```text
level=WARN msg="AI Server từ chối JWT của camera" request_id=… device_id=esp32_cam_01 event=image_ingest stage=ai_response upstream_status=401 ai_duration_ms=184
```

Ở mức `INFO` mặc định, đọc kết quả chính và các cảnh báo hoặc lỗi. Đặt `LOG_LEVEL=debug` trên Render để xem thêm tra cứu thành công, lượt phát WebSocket và từng lô dữ liệu. Khi có lỗi từ thư viện, `error_kind` cho biết nhóm lỗi như `timeout` hoặc `dns` nếu nhận diện được, và `error_codes` chứa mã lỗi của cơ sở dữ liệu khi có. Log chỉ giữ loại lỗi và mã cần cho chẩn đoán để tránh ghi URL hoặc thông tin xác thực.

| `event` | Nội dung |
| --- | --- |
| `server` | Nạp cấu hình, kết nối MongoDB, chuẩn bị index, cổng HTTP và kết quả dừng server. |
| `http` | Phương thức, route, mã HTTP, số byte phản hồi và thời gian xử lý. Health check thành công xuất hiện ở mức `DEBUG`. |
| `device_register`, `device_list`, `telemetry_history`, `image_latest` | Cấp JWT, tra cứu MongoDB, số bản ghi tìm được và lỗi gửi phản hồi. |
| `sensor_ws` | Xác thực, kết nối, ngắt kết nối và số gói đưa vào hàng đợi, sai JSON hoặc bị bỏ do hàng đợi đầy. `accepted` là số gói vào hàng đợi. |
| `telemetry_hub` | Số worker, số bản ghi đã lưu, lỗi ghi theo lô và số gói còn trong hàng đợi khi worker dừng. |
| `dashboard_ws` | Số kết nối, thống kê cuối phiên và lỗi khi gửi hoặc đọc. Mức `DEBUG` ghi chi tiết các frame và sự kiện ảnh đã vào hàng đợi. |
| `image_ingest` | Xác thực camera, gọi AI, mã phản hồi của Flask, lưu kết quả và trả phản hồi cho camera. |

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
