---
title: 品牌
---

品牌插件将平台装扮成本安装自己的样式：名称、每种主题下按钮、链接和高亮的颜色、Logo、浏览器标签页的网站图标、登录页背景以及所有其他页面的背景。在 **插件** 页面开启它，然后在管理后台的 **品牌** 页面进行设置，这需要 `settings:write` 权限。

## 名称与配色 {#name-and-colours}

名称是平台的 `site_name`，用作标签页、侧边栏、登录页和邮件的标题；页面会将名称与其他品牌设置一起编辑，并提供重置操作，将其恢复为平台默认值（`IDEKube` 或部署设置）。颜色属于 `branding` 设置区：

| 字段 | 含义 |
|---|---|
| `primary` | 浅色主题中的颜色，格式为 `#rrggbb`；留空则保留平台的颜色。 |
| `primary_dark` | 深色主题中的颜色；留空则调亮 `primary`。 |

颜色上的文字会根据可读性使用深色或白色。登录页的光晕也会跟随该颜色。

## 图片 {#images}

| 图片 | 显示位置 | 最大大小 |
|---|---|---|
| Logo | 以正方形显示在侧边栏和登录页。 | 512 KiB |
| 网站图标 | 显示在浏览器标签页中；未设置时跟随 Logo 和当前主题色。 | 256 KiB |
| 登录页背景 | 铺满登录页的背景。 | 4 MiB |
| 应用背景 | 登录后铺在每个页面后面，其上覆盖一层主题背景色，使页面内容在两种主题中都保持清晰可读。 | 4 MiB |

### 自动默认网站图标 {#automatic-default-favicon}

未上传自定义 **网站图标** 时，浏览器标签页图标会自动与 Logo 和当前主题保持同步：

- **有自定义 Logo**：位图 Logo 会在浏览器中高质量缩小为 64×64 PNG（在正方形框内保持宽高比），SVG Logo 则保持矢量清晰度；当 SVG 使用 `currentColor` 时，会自动应用当前主题的主色。
- **没有自定义 Logo**：平台会使用当前主题的 `--primary` 和 `--primary-foreground` 令牌为默认六边形标志着色，并在浅色/深色模式、品牌颜色或调色板变化时实时更新。
- **有自定义网站图标**：上传的网站图标会覆盖自动行为；重置后会立即恢复为跟随 Logo 和主题色。

未设置自定义网站图标时，**品牌** 页面会在 **网站图标** 行中实时预览实际生效的网站图标。

### SVG 矢量 Logo 和网站图标 {#svg-vector-logos-and-favicons}

**Logo** 和 **网站图标** 除了支持 PNG、WebP、JPEG、GIF 和 ICO，还支持清晰的 SVG 矢量图（`.svg` / `image/svg+xml`）。SVG 网站图标直接以矢量形式上传，并通过 `<link rel="icon" type="image/svg+xml">` 向浏览器声明；SVG Logo 会在裁剪对话框中提供 **直接上传原始 SVG** 操作，使其在任何大小下都保持矢量清晰度。

存储之前，后端会从字节中检测 SVG（支持可选的 UTF-8 BOM、XML 声明、注释和 DOCTYPE 序言），并通过移除 `<script>`、`<foreignObject>`、`on*` 事件属性、危险的 `javascript:` / `data:text/html` / `data:image/svg+xml` URI、主动元素和 DTD 来清理 XML，同时保留无害的矢量路径、渐变、样式和 `<use>` 引用。提供的 SVG 还带有 `Content-Security-Policy: default-src 'none'; style-src 'unsafe-inline'; sandbox` 和 `X-Content-Type-Options: nosniff`。

### 裁剪和压缩大型背景图 {#cropping-and-compressing-large-backgrounds}

上传 Logo、位图网站图标、登录页背景或应用背景时，会打开交互式裁剪对话框，支持拖动平移、缩放滑块和滚轮控制，并实时显示源图和输出图的尺寸及大小：

- **Logo 和位图网站图标** 裁剪为 `1:1` 正方形（Logo 为 `512×512`，不超过 512 KiB；网站图标为 `256×256`，不超过 256 KiB）。
- **登录页背景和应用背景** 接受超过 4 MiB 的大型源图（浏览器中最大 50 MiB），可选择 `16:9`、`16:10`、`4:3` 或原始宽高比，最大为 `2560×1440`，并自动压缩为 WebP（必要时回退为 JPEG）；如有需要，会逐步降低质量和尺寸，确保上传的文件始终小于服务器的 4 MiB 限制。

现有图片可以通过 **裁剪** 重新构图（通过同源 API 路由获取，因此即使配置了 CDN，画布编辑也能正常工作），任何已上传的品牌图片都可以通过 **恢复默认** 恢复为平台默认图片（`DELETE /v1/branding/images/<name>`）。

设置和移除图片分别审计为 `branding.image_set` 和 `branding.image_delete`。

## CDN 分发 {#cdn-distribution}

图片存储在 PostgreSQL 中，并通过 `GET /v1/branding/images/<name>` 公开提供，可与其他平台公开静态资源（如用户头像）一样，顺畅地作为 CDN 源站：

- **不可变的版本化缓存**：`/v1/meta` 发布带版本的 URL（`/v1/branding/images/<name>?v=<digest>`；设置 `platform.cdn_url` 时为 `<cdn_url>/v1/branding/images/<name>?v=<digest>`）。`?v=` 与当前摘要匹配的请求会收到 `Cache-Control: public, max-age=31536000, immutable`；无版本或版本过期的请求会收到 `Cache-Control: public, max-age=60, must-revalidate`，使代理不会永久固定过期资源。
- **条件请求**：响应包含强 `ETag: "<sha256>"`，并对匹配的 `If-None-Match` 请求头返回 `304 Not Modified`。
- **跨域响应头**：响应包含 `Access-Control-Allow-Origin: *`、`Cross-Origin-Resource-Policy: cross-origin`、`Vary: Origin` 和 `X-Content-Type-Options: nosniff`，使 CDN 提供的图片可在 `<img>`、`<link rel="icon">` 和跨域画布操作中顺畅使用。

将 CDN 分发的源站指向 IDEKube API 服务器（转发 `/v1/branding/images/*`，并将 `v` 查询参数纳入缓存键），然后在 **系统设置 → 平台** 下配置 `cdn_url`（或通过 `PATCH /v1/settings/platform`；参见[运行时设置](../administration/settings.md#platform)）。

浏览器会保留上次显示的内容，并在页面加载前绘制，因此每次访问时都不会闪现平台自身的颜色和网站图标。

## 关闭插件 {#turning-it-off}

平台会立即恢复一贯的外观；颜色和图片会保留，供再次开启插件时使用。
