# Zimo

Zimo 是一个只通过 RESTful JSON API 对外提供能力的手写识别与字符分割引擎。
分割接口包含识别步骤，会返回本次识别结果以及基于整笔划分的字符分组。

## 架构

```text
zimo/
├── cmd/zimo/          # 唯一入口：启动 HTTP 服务
├── internal/api/      # API 层：路由、JSON 契约、状态码、CORS
├── internal/core/     # Core 层：引擎门面、模型管理、识别与分割算法
├── models/            # 运行时模型目录，模型文件由 Git 忽略
└── docs/openapi.yaml  # OpenAPI 3 接口契约
```

依赖方向固定为 `cmd -> api -> core`。Core 位于 `internal/core`，外部 Go 程序无法直接
导入；程序也不提供网页、识别 CLI、样例接口或旧版接口。其他平台只能通过 REST API
调用引擎。

## 启动

需要 Go 1.23 或更高版本。

```bash
go run ./cmd/zimo
```

默认监听 `127.0.0.1:8765`，模型目录为当前工作目录下的 `models`。本机访问地址为
`http://127.0.0.1:8765/api/v1`。

```bash
go build -trimpath -o bin/zimo ./cmd/zimo
bin/zimo --listen 0.0.0.0:8765 --models ./models
```

可用参数：

| 参数 | 环境变量 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `--listen` | `ZIMO_LISTEN` | `127.0.0.1:8765` | HTTP 监听地址 |
| `--models` | `ZIMO_MODELS_DIR` | `models` | 模型存储目录 |

命令行参数优先于环境变量。`--listen 0.0.0.0:8765` 会允许其他主机访问；服务本身
不包含鉴权，公网部署时应在反向代理层配置 TLS 和访问控制。

## 模型目录

模型统一存储在 `models/`。Go 服务不包含网络下载逻辑，只读取本地
`models/index.json` 和模型文件；缺少索引或模型文件时请求返回
`503 model_unavailable`。

`.gitignore` 忽略 `models/` 下的模型和索引，只允许提交空的 `models/keep`，
从而在 Git 中保留目录结构。离线部署时可把已有实例的完整 `models/` 内容复制到部署
目录。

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
make test
make vet
make build
```

项目没有 CGO 依赖，可以构建为不同平台的可执行文件：

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o bin/zimo-linux-amd64 ./cmd/zimo
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -o bin/zimo-windows-amd64.exe ./cmd/zimo
```

部署时只需分发对应平台的可执行文件和按需提供 `models/` 目录。

本地模型和 `testdata/` 测试语料均不提交到 Git；依赖这些文件的测试在文件不存在时会
自动跳过。
