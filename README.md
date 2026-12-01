# TÀI LIỆU HƯỚNG DẪN TÍCH HỢP THIẾT BỊ IOT & CENTRAL SERVER
**Hệ thống:** Smart Greenhouse (Nhà màng thông minh)  
**Phiên bản API:** v1.0  
**Domain Server:** `handshake.huyn.site`  

---

## 1. Tổng quan kiến trúc kết nối
1. **ESP8266 cảm biến** gửi metrics qua `wss://handshake.huyn.site/ws/sensors`. CentralServer lấy `device_id` từ JWT, lưu metrics vào MongoDB và phát lên dashboard.
2. **ESP32 camera** gửi JPEG bằng `POST /api/v1/devices/image` tới CentralServer. CentralServer chuyển tiếp ảnh tới Flask và phát kết quả phân tích lên dashboard theo ID của camera.

Mỗi thiết bị dùng một `device_id` và JWT riêng. Dashboard công khai đọc danh sách thiết bị và telemetry.

---

## 2. Cấp JWT cho thiết bị

Trên Render, đặt `DEVICE_REGISTRATION_KEY` là một khóa ngẫu nhiên riêng. Có thể tạo 32 byte ngẫu nhiên bằng `openssl rand -hex 32`. Render tiếp tục dùng `JWT_SECRET` để ký JWT HS256. Khi bật AI, Flask dùng cùng giá trị qua biến `JWT_SECRET_KEY`.

Chạy PowerShell trên máy của người cấp token. Nhập ID đã dùng trong telemetry cho ESP8266 và một ID riêng cho ESP32 camera.

```powershell
$deviceId = Read-Host 'Device ID'
$registrationKey = Read-Host 'Device registration key' -AsSecureString
$credential = [System.Net.NetworkCredential]::new('', $registrationKey)
$device = Invoke-RestMethod -Method Post `
  -Uri 'https://handshake.huyn.site/api/v1/devices/register' `
  -Headers @{ Authorization = "Bearer $($credential.Password)" } `
  -ContentType 'application/json' `
  -Body (@{ device_id = $deviceId } | ConvertTo-Json -Compress)
$device.token
```

API trả `201` khi tạo thiết bị hoặc `200` khi cấp lại cho ID đã có. JWT có hạn 365 ngày và được trả cho người gọi đã xác thực. Nếu cấp lại, JWT cũ vẫn có hiệu lực đến khi hết hạn. Route cấp JWT trả `503` khi chưa cấu hình khóa đăng ký.

### Đồng bộ thiết bị đã gửi telemetry

Từ thư mục CentralServer, trên máy đã được Atlas cho phép kết nối, chạy các lệnh sau. Lệnh lấy `MONGO_URI` và `MONGO_DB_NAME` từ biến môi trường hoặc đọc giá trị còn thiếu trong `.env` ở thư mục hiện tại. Tên database của đồ án là `iot`.

```powershell
go run ./cmd/sync-devices
go run ./cmd/sync-devices -apply
go run ./cmd/sync-devices
```

Lần chạy đầu liệt kê ID đang có và ID còn thiếu. `-apply` thêm document có `_id` bằng `sensor_telemetry.device_id` cho ID còn thiếu. Lần cuối kiểm tra kết quả. Đăng ký camera bằng API cấp JWT vì camera chỉ gửi ảnh.

Để chỉ đồng bộ bốn ID của đồ án, truyền danh sách sau. Có thể bỏ `-apply` để xem trước.

```powershell
go run ./cmd/sync-devices -apply plant_node_01 plant_node_02 esp8266 esp32_cam_01
```

Sau khi thêm ID camera, gọi API cấp JWT nếu cần token cho ESP32.

---

## 3. Luồng 1: Truyền dữ liệu cảm biến (WebSocket Stream)

### 3.1. Địa chỉ kết nối (Handshake URL)
Vi điều khiển mở kết nối WebSocket bảo mật (TLS/SSL) kèm token qua Query Parameter:
```text
wss://handshake.huyn.site/ws/sensors?token=DEVICE_JWT
```

* **Giao thức:** `wss://` (Cổng mặc định: `443`).
* **Trạng thái thành công:** HTTP Status `101 Switching Protocols`.
* **Trường hợp lỗi:**
  * `401 Unauthorized`: Token bị thiếu, sai secret key hoặc đã hết hạn.

### 3.2. Cấu trúc gói tin Telemetry (Gửi định kỳ)
Sau khi kết nối mở thành công, thiết bị gửi gói tin dạng chuỗi JSON thô (Text Frame):

```json
{
  "timestamp": "2026/11/05 08:30:00",
  "metrics": {
    "temperature": 27.5,
    "humidity": 78.4,
    "soil_moisture": 54.1,
    "lux": 9400.0,
    "co2_ppm": 420.0
  }
}
```

#### Quy chuẩn các trường:
| Trường | Kiểu dữ liệu | Bắt buộc | Ghi chú |
| :--- | :--- | :---: | :--- |
| `timestamp` | `string` | Không | Định dạng `"yyyy/mm/dd hh:mm:ss"`. Nếu ESP8266 chưa đồng bộ thời gian, CentralServer dùng thời điểm nhận gói. |
| `metrics` | `object` | **Có** | Chứa danh sách các cặp đo lường `key: value`. Hệ thống thiết kế dạng linh hoạt (schemaless), có thể gửi bất kỳ loại cảm biến nào dạng số thực/số nguyên. |

ESP8266 có thể dùng cơ chế tự kết nối lại của thư viện WebSocket khi mất mạng.

---

## 4. Luồng 2: Tải ảnh cây trồng để phân tích AI (HTTP REST)

Khi ESP32 camera chụp được ảnh lá hoặc cây trồng, gửi ảnh tới CentralServer:

* **Endpoint:** `POST https://handshake.huyn.site/api/v1/devices/image`
* **Headers bắt buộc:**
  ```http
  Authorization: Bearer DEVICE_JWT
  Content-Type: image/jpeg
  ```
* **Body:** Dữ liệu nhị phân (Raw binary bytes) của file ảnh JPEG từ buffer của camera.
* **Giới hạn dung lượng ảnh gửi lên** là 15 MiB.

### Mã phản hồi HTTP:
* `200 OK`: Ảnh hợp lệ, đã được server tiếp nhận và chuyển tiếp thành công sang AI model.
* `401 Unauthorized`: Token bị từ chối hoặc thiếu header Authorization.
* `413 Payload Too Large`: Dung lượng ảnh vượt quá 15 MiB.
* `502 Bad Gateway`: Lỗi khi trung chuyển ảnh sang cụm máy chủ AI.
* `503 Service Unavailable`: CentralServer chưa cấu hình `AI_SERVER_URL`.
* `504 Gateway Timeout`: AI Server phản hồi quá thời hạn.

Khi Flask và Ngrok đang tắt, có thể để trống `AI_SERVER_URL` trên Render. CentralServer vẫn phục vụ telemetry và dashboard. Khi demo, bật Flask và Ngrok trên máy chạy AI, kiểm tra `GET /health` của Ngrok, rồi đặt `AI_SERVER_URL` thành URL gốc HTTPS của tunnel.

Mỗi kết quả thành công thay thế bản ghi mới nhất của camera trong collection `camera_image_analysis`. Dashboard đọc ảnh và chẩn đoán qua `GET /api/v1/devices/{device_id}/image/latest`. API trả `204` trước lần phân tích thành công đầu tiên và vẫn phục vụ kết quả đã lưu khi Flask tắt.

---

## 5. Ví dụ kết nối cảm biến ESP8266 (Arduino C++)

```cpp
#include <ESP8266WiFi.h>
#include <WebSocketsClient.h>
#include <ArduinoJson.h>

const char* ssid     = "YOUR_WIFI_SSID";
const char* password = "YOUR_WIFI_PASSWORD";

const char* ws_host = "handshake.huyn.site";
const int   ws_port = 443;
const char* ws_path = "/ws/sensors?token=DEVICE_JWT";

WebSocketsClient webSocket;
unsigned long lastSend = 0;

void webSocketEvent(WStype_t type, uint8_t * payload, size_t length) {
  switch(type) {
    case WStype_CONNECTED:
      Serial.println("[WS] Đã kết nối thành công tới Central Server!");
      break;
    case WStype_DISCONNECTED:
      Serial.println("[WS] Mất kết nối, đang tự động kết nối lại...");
      break;
    case WStype_TEXT:
      Serial.printf("[WS] Server phản hồi: %s\n", payload);
      break;
    case WStype_ERROR:
      Serial.println("[WS] Lỗi kết nối!");
      break;
  }
}

void setup() {
  Serial.begin(115200);
  WiFi.begin(ssid, password);
  while (WiFi.status() != WL_CONNECTED) {
    delay(500);
    Serial.print(".");
  }
  Serial.println("\nWiFi đã kết nối thành công.");

  // Thiết lập WebSocket SSL/TLS trên cổng 443
  webSocket.beginSSL(ws_host, ws_port, ws_path);
  webSocket.onEvent(webSocketEvent);
  webSocket.setReconnectInterval(5000);
}

void loop() {
  webSocket.loop();

  // Gửi telemetry định kỳ mỗi 10 giây
  if (millis() - lastSend > 10000) {
    lastSend = millis();

    StaticJsonDocument<256> doc;
    JsonObject metrics = doc.createNestedObject("metrics");
    metrics["temperature"]   = 28.4;
    metrics["humidity"]      = 75.2;
    metrics["soil_moisture"] = 60.1;
    metrics["lux"]           = 10250.0;

    String jsonString;
    serializeJson(doc, jsonString);

    webSocket.sendTXT(jsonString);
    Serial.println("[WS] Đã gửi: " + jsonString);
  }
}
```
