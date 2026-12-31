# Zimo

Zimo 是一个只通过 RESTful JSON API 对外提供能力的手写识别与字符分割引擎。
分割接口包含识别步骤，会返回本次识别结果以及基于整笔划分的字符分组。

> 当前暂不提供模型文件。如需相关模型，请通过 zwying0814@gmail.com 邮件联系或交流。

## 架构

```text
zimo/
├── apps/
│   ├── api/           # Go REST API 服务与模型目录
│   │   ├── cmd/zimo/  # 服务入口
│   │   ├── internal/  # API 与识别引擎
│   │   └── docs/      # OpenAPI 3 接口契约
│   └── web/           # Rsbuild + React + TypeScript 前端
├── package.json       # pnpm 工作区根配置
└── pnpm-workspace.yaml
```

依赖方向固定为 `apps/api/cmd -> apps/api/internal/api -> apps/api/internal/core`。
前端位于 `apps/web`，使用 Rsbuild、React 和 TypeScript 实现手写识别与切分面板。

## 开发

需要 pnpm 12 或更高版本、Go 1.26 或更高版本。Air 已列为 Go tool，无需单独安装。

```bash
pnpm install
pnpm dev
```

`pnpm dev` 会同时启动 Rsbuild 前端和 Air 监听的 Gin API；前端 `/api` 请求代理到本机 `127.0.0.1:8765`。API 服务也可单独启动：

```bash
pnpm --filter @zimo/api dev
```

在 `apps/api/.env` 配置 `ZIMO_LANGUAGES`，可从 `apps/api/.env.example` 复制后修改。用逗号分隔启用语言，例如 `en-US,zh-Hani`。Air 本地开发和 Compose 都读取该配置；未设置时默认只开放 `en-US`。

## 启动

需要 Go 1.26 或更高版本。

```bash
cd apps/api
go run ./cmd/zimo
```

默认监听 `127.0.0.1:8765`，模型目录为当前 API 工作目录下的 `models`。本机访问地址为
`http://127.0.0.1:8765/api/v1`。

```bash
go build -trimpath -o ../../bin/zimo ./cmd/zimo
../../bin/zimo --listen 0.0.0.0:8765 --models ./models
```

以上命令均在 `apps/api` 目录内执行。

可用参数：

| 参数 | 环境变量 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `--listen` | `ZIMO_LISTEN` | `127.0.0.1:8765` | HTTP 监听地址 |
| `--models` | `ZIMO_MODELS_DIR` | `models` | 模型存储目录 |
| — | `ZIMO_LANGUAGES` | `en-US`（开发与 Compose） | 限制 API 可用的语言标签，逗号分隔 |

命令行参数优先于环境变量。`--listen 0.0.0.0:8765` 会允许其他主机访问；服务本身
不包含鉴权，公网部署时应在反向代理层配置 TLS 和访问控制。

## 模型目录

模型默认存放在 `apps/api/models/`，也可以通过 `--models` 或 `ZIMO_MODELS_DIR` 指定其他目录。
该目录需要包含以下内容：

- `index.json`：支持的语言及每种语言对应模型文件的索引。
- 模型文件：按内容哈希（SHA-1）命名的 RecoSpec、TFLite 以及可选的 FST 等文件。

Zimo 只读取本地模型，不会自动下载，也不会在模型缺失时尝试补齐。Core 首次使用某个
语言时，会从模型目录加载所需文件并校验 SHA-1 哈希，之后在进程内复用已加载的模型。
如果缺少 `index.json`、所需模型文件，或文件哈希不匹配，请求会返回
`503 model_unavailable`。

`.gitignore` 忽略 `apps/api/models/` 下除 `.gitkeep` 之外的全部内容，因此模型文件和
索引不会提交到 Git，仓库中只保留空目录占位文件。部署前需要自行准备完整的
`apps/api/models/` 目录：可以从已有实例复制，或者通过 zwying0814@gmail.com 邮件联系获取。
复制时请保持 `index.json` 与模型文件的相对位置不变。

## Docker 一键部署

需要 Docker 和 Docker Compose，并先把完整的模型文件放入 `apps/api/models/`。
镜像使用多阶段构建：先构建 React 前端，再编译 API，并将静态文件复制到 `/app/web`。
运行镜像基于 `scratch`，包含静态编译的 Linux 二进制 `/app/zimo`、前端静态文件
`/app/web` 和空的 `/app/models` 挂载点；不包含 shell、包管理器、`curl`、`wget` 或模型文件。

```bash
docker compose up -d --build
docker compose ps
curl http://127.0.0.1:8765/api/v1/languages
```

部署后访问 `http://127.0.0.1:8765/` 使用手写页面，访问
`http://127.0.0.1:8765/docs/` 查看 API 文档。前端与 API 共用同一端口。

容器通过只读卷挂载读取宿主机模型：

```text
./apps/api/models -> /app/models (ro)
```

模型不会进入构建上下文或镜像。容器以非 root 用户（UID/GID `65532`）运行，因此
宿主机模型文件需要对该用户可读。修改宿主机端口时可以使用：

```bash
ZIMO_PORT=9000 docker compose up -d --build
```

常用运维命令：

```bash
docker compose logs -f --tail=200 zimo
docker compose down
```

也可以直接使用 Docker：

```bash
docker build -t zimo:local .
docker run -d --name zimo --restart unless-stopped \
  -p 8765:8765 \
  -v "$PWD/apps/api/models:/app/models:ro" \
  zimo:local
```

镜像健康检查由二进制自身执行 `zimo healthcheck` 访问
`/api/v1/languages`，该接口能确认服务进程和本地模型索引均可用。

### 自动发布镜像

`.github/workflows/image.yml` 在推送 `v*` tag 时自动构建
`linux/amd64` 与 `linux/arm64` 多架构镜像并发布到 GHCR：

```text
ghcr.io/zwying0814/zimo:<version>
ghcr.io/zwying0814/zimo:latest
```

发布新版本时先提交代码，再创建并推送 tag：

```bash
git tag v0.1.0
git push origin v0.1.0
```

也可以在 GitHub Actions 页面手动运行 `Image` 工作流，此时发布
`ghcr.io/zwying0814/zimo:edge`。工作流使用自带的 `GITHUB_TOKEN`，
无需额外配置镜像仓库密钥。

发布后的镜像可以直接拉取并在服务器上挂载已有模型：

```bash
docker pull ghcr.io/zwying0814/zimo:0.1.0
docker run -d --name zimo --restart unless-stopped \
  -p 8765:8765 \
  -v "$PWD/apps/api/models:/app/models:ro" \
  ghcr.io/zwying0814/zimo:0.1.0
```

GitHub Packages 默认是私有包。修改为 Public 后可以匿名拉取；保持私有则需要在
服务器上执行 `docker login ghcr.io`，使用具备 `read:packages` 权限的凭证。

## REST API

所有响应使用统一 JSON 包装：

```json
{
  "ok": true,
  "data": {}
}
```

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| `GET` | `/api/v1` | API 发现信息 |
| `GET` | `/api/v1/health` | 服务健康检查 |
| `GET` | `/api/v1/languages` | 获取本地模型索引支持的语言 |
| `POST` | `/api/v1/recognitions` | 只做识别 |
| `POST` | `/api/v1/segmentations` | 识别并分割字符 |

POST 请求必须使用 `Content-Type: application/json`，未知字段会被拒绝，请求体上限为
16 MiB。笔画格式如下：

```json
{
  "language": "en-US",
  "use_lm": false,
  "nbest": 5,
  "strokes": [
    {
      "x": [10.0, 12.0, 15.0],
      "y": [20.0, 26.0, 31.0],
      "t": [0, 16, 33]
    }
  ]
}
```

`language` 省略时使用 `en-US`；`use_lm` 默认关闭；`nbest` 范围为 0 到 10，0 表示
默认值 5。`t` 可以省略。

### 识别

```bash
curl -sS http://127.0.0.1:8765/api/v1/recognitions \
  -H 'Content-Type: application/json' \
  --data-binary @request.json
```

识别响应的 `data` 直接包含识别字段，不包含切分结果：

```json
{
  "ok": true,
  "data": {
    "language": "en-US",
    "text": "hi",
    "score": -0.01,
    "candidates": [{"text": "hi", "score": -0.01}],
    "blank": 313,
    "num_frames": 8,
    "has_lm": false,
    "elapsed_ms": 22.5
  }
}
```

### 识别并分割

请求体与识别接口相同，还可以额外提供 `target` 和 `weights`：

```json
{
  "language": "en-US",
  "use_lm": false,
  "nbest": 1,
  "target": "hi",
  "weights": {
    "gap_weight": 2.0,
    "overlap_penalty": 4.0,
    "anchor_penalty": 1.5,
    "internal_gap_penalty": 0.8
  },
  "strokes": []
}
```

```bash
curl -sS http://127.0.0.1:8765/api/v1/segmentations \
  -H 'Content-Type: application/json' \
  --data-binary @request.json
```

分割响应中的 `data.recognition` 是本次识别结果，`data.segmentation` 包含曲线帧、
CTC 对齐和两种整笔分组：

```json
{
  "ok": true,
  "data": {
    "language": "en-US",
    "recognition": {
      "text": "hi",
      "score": -0.01,
      "candidates": [],
      "blank": 313,
      "num_frames": 8,
      "has_lm": false
    },
    "segmentation": {
      "frame_sources": [],
      "frame_tokens": [],
      "alignments": [],
      "groups_hybrid": [
        {
          "char": "h",
          "stroke_indices": [0, 1],
          "anchor_frame": 0,
          "bbox": [10, 10, 50, 80]
        }
      ],
      "groups_midpoint": []
    },
    "elapsed_ms": 24.1
  }
}
```

完整字段约束见 `docs/openapi.yaml`。

## 错误

错误使用对应 HTTP 状态码和统一结构：

```json
{
  "ok": false,
  "error": {
    "code": "invalid_request",
    "message": "invalid input: strokes must contain at least one stroke"
  }
}
```

常见状态码包括 `400` 输入无效、`404` 语言不支持、`405` 方法不允许、`413` 请求
过大、`415` 媒体类型错误和 `503` 模型暂不可用。

## 验证

```bash
pnpm --filter @zimo/api test
pnpm --filter @zimo/api vet
pnpm --filter @zimo/api build
```

项目没有 CGO 依赖，可以构建为不同平台的可执行文件：

```bash
cd apps/api
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o ../../bin/zimo-linux-amd64 ./cmd/zimo
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -o ../../bin/zimo-windows-amd64.exe ./cmd/zimo
```

部署时只需分发对应平台的可执行文件和按需提供 `apps/api/models/` 目录。

本地模型和 `testdata/` 测试语料均不提交到 Git；依赖这些文件的测试在文件不存在时会
自动跳过。
