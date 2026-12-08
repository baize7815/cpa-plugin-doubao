# CPA Doubao

把豆包电脑版「天天领额度」每日签到接进 [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) 的原生插件。多账号、每日自动错峰签到、状态面板。

> [!WARNING]
> 本项目仅供学习与技术交流。请使用你自己有权使用的账号，遵守豆包的服务条款。签到接口是未公开的活动接口，自动化行为本身可能不符合服务条款，使用后果由使用者自行承担。建议只给自己用、低频运行。

## 这是什么

豆包电脑版有个「天天领额度」活动：每天签到送 200 活动额度（周一翻倍），连续签到有累计奖励，断签从头算。问题是得每天记着点那一下。

这个插件替你点。它不发模型请求——签到送的额度只能在豆包电脑版里用，不能当 API 调。所以插件只做三件事：多账号凭证管理、每日自动签到、状态面板。

## 特性

| 能力 | 说明 |
| --- | --- |
| `auth_provider` | **支持手机扫码免抓包登录**（面板直接扫码 + CPA 原生 OAuth 授权网页链接扫码），自动提取保存 Cookie 与昵称；同时保留手动粘贴 Cookie |
| `management_api` | 控制面板 + 扫码添加多账号 + 在线保存全局签到配置 + 手动/批量签到 |
| `quota_provider` | 把签到状态、连续天数映射成 CPA 额度面板 |
| 自动调度 | 每日基准时间 ±3 小时内按账号随机错峰，串行执行，过期不补跑 |
| 幂等 | 「今日已签到」判定为成功；同一账号同一天不会重复提交 |
| 配置驱动 | 接口地址、请求体、请求头、判定关键词全可在网页面板直接保存，官方改版无需改代码 |

## 安装

需要支持原生插件的 CPA（推荐 `v8.0.69` 或更新）。

1. 编译得到 `bin/doubao.dll`（见 [本地构建](#本地构建)），或使用发布包；
2. 放到 `<CPA 数据目录>/plugins/windows/amd64/doubao.dll`；
3. 在 `config.yaml` 启用并配置：

```yaml
plugins:
  enabled: true
  configs:
    doubao:
      enabled: true
      checkin_url: "https://www.doubao.com/xxxxx/api/xxxx/checkin"   # 抓包获取，必填
      checkin_method: POST
      checkin_body: '{"activity_id":123}'
      extra_headers: '{"x-csrf-token":"..."}'
      auto_checkin_enabled: true
      auto_checkin_time: "09:00"
      checkin_window_hours: 3
```

4. 重启 CPA，管理页面插件列表确认 `doubao` 已加载。

## 抓包（唯一需要手动的一步）

官方没有公开签到接口，活动页还会改版，所以插件不写死地址——你抓一次，填进配置。

1. 浏览器打开 <https://www.doubao.com>，确认已登录；
2. F12 → Console；若提示 "Don't paste code"，先手打 `allow pasting` 回车；
3. 复制 `tools/capture-snippet.js` 全部内容，粘贴进 Console，回车；
4. 回到页面，正常点一次「签到」；
5. Console 会打印可直接粘贴的配置（`checkin_url` / `checkin_method` / `checkin_body` / `extra_headers`）和接口原始响应；
6. 取 Cookie：Network 面板 → 任一请求 → Request Headers → `Cookie` → Copy value。

脚本不会打印 Cookie。那等同于你的登录态，别截图、别外传。

> **UA 很关键**：活动页会校验是否电脑版客户端，实测判据是 User-Agent 里有没有 `SamanthaDoubao` 子串，不带会被「仅支持在豆包电脑版参与」拦掉。插件默认 UA 已带该标识，不建议改掉。

## 添加账号（支持直接扫码，无需手动找 Cookie）

支持两种零抓包扫码方式（任选其一）：

1. **在「豆包签到」面板直接扫码（最省事）**：
   - 打开管理页面左侧插件菜单 **「豆包签到」**（或访问 `http://<CPA地址>/v0/resource/plugins/doubao/panel`）；
   - 点击 **「获取登录二维码」**，用手机 **豆包 App** 或 **抖音 App** 扫一扫并点击确认登录；
   - 云端自动提取登录态、识别豆包昵称与 UID 并落盘保存，支持连续扫多个账号。
2. **在 CPA 原生「认证文件 / OAuth 登录」页打开网页链接扫码**：
   - 和其他 OAuth 插件一致，点击 **「豆包」** 生成网页登录链接并打开，扫码确认即自动入库。

（面板底部仍保留「手动粘贴 Cookie」折叠项作为备用，也可直接在 `oauth/` 目录放凭证 JSON。）

```json
{
  "type": "doubao",
  "provider": "doubao",
  "account_id": "doubao-main",
  "cookie": "<完整 Cookie>",
  "label": "主号"
}
```

账号级覆盖（留空则用全局配置）：

```json
{
  "checkin_url": "https://...",
  "checkin_method": "POST",
  "checkin_body": "{\"activity_id\":123}",
  "extra_headers": {"x-csrf-token": "..."}
}
```

## 配置项

| 字段 | 默认 | 说明 |
| --- | --- | --- |
| `checkin_url` | 空 | 签到接口完整地址，**必填**，留空则不签到 |
| `checkin_method` | `POST` | 请求方法 |
| `checkin_body` | 空 | 请求体，原样发送 |
| `extra_headers` | `{}` | 额外请求头，JSON 对象 |
| `user_agent` | 含 `SamanthaDoubao` | User-Agent，**别去掉客户端标识** |
| `referer` | `https://www.doubao.com/` | Referer |
| `timeout_seconds` | `20` | 单次请求超时 |
| `retry` | `3` | 网络失败重试次数 |
| `retry_backoff_seconds` | `3` | 重试退避基数（带随机抖动） |
| `success_keywords` | `签到成功,领取成功,签到完成,success` | 成功关键词 |
| `already_keywords` | `已签到,已经签到,今日已领,重复签到,already` | 已签到关键词，**优先于成功关键词** |
| `auth_keywords` | `未登录,登录已过期,unauthorized,401,403` | 登录态失效关键词 |
| `risk_keywords` | `风控,验证,captcha,risk,verify,频繁` | 疑似风控关键词 |
| `auto_checkin_enabled` | `true` | 是否自动签到 |
| `auto_checkin_time` | `09:00` | 每日基准时间（宿主本地时间） |
| `checkin_window_hours` | `3` | 基准时间两侧随机窗口；`09:00` + `3` 即 06:00–12:00 |
| `state_dir` | `data/doubao` | 状态文件目录，相对 CPA 工作目录 |

判定优先级：**已签到 → 成功关键词 → 风控 → 鉴权失败 → HTTP 2xx 兜底**。

「已签到」排第一是有原因的：这类响应里往往同时含「签到」二字，顺序反了会把重复签到误报成新领取。

## 调度行为

- 每 5 分钟检查一次启用中的账号；
- 每账号每天在窗口内抽一个执行时间并持久化，重启不重抽；
- 每日打乱账号顺序，串行执行；
- 新加入的账号使用窗口内剩余时段；
- **过期不补跑**：今天窗口过了就不再补，直接等明天；
- 自动提交前复核账号是否仍启用。

状态写入 `data/doubao/state.json`（原子写入），可用 `CPA_DOUBAO_STATE_PATH` 覆盖路径。

## 本地构建

需要 Go 1.24+ 与 mingw64 gcc：

```sh
make test    # go vet + 单元测试
make build   # 产出 bin/doubao.dll
```

## 已知限制

- Cookie 会失效（通常几周到几个月），失效后面板显示 `auth_failed`，需重新抓 Cookie 更新；
- 签到接口未公开且会改版，改版后需重新抓包更新配置；
- 活动页校验电脑版客户端，纯 HTTP 方案依赖 UA 标识；若官方加强校验，需改用浏览器方案；
- 额度只能在豆包电脑版内使用，不能通过本插件调用模型。

## 许可

MIT
