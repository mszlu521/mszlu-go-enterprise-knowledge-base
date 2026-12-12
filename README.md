# 企业知识库实战：Go 示例源码

这份仓库对应《企业知识库实战：复杂文档、混合检索与 GraphRAG》。先按课程步骤创建和修改自己的项目，再用这里的文件核对实现。

## 环境

- Go 1.25.7
- Docker Compose v2
- PostgreSQL/pgvector、Docling Serve、Ollama 和 Text Embeddings Inference 按对应章节启动
- 练习数据均为虚构资料，不包含企业内部文档

## 检查 Go 代码

在仓库根目录运行：

```sh
go test ./...
go vet ./...
```

Windows PowerShell 可直接运行相同命令。

## 重排问题集

第一次启动会下载 CPU 推理镜像与模型权重：

```sh
docker compose -f reranker-compose.yaml up -d
go run . -command rerank-eval -data data/corpus.json -reranker-url http://127.0.0.1:15002/rerank
```

模型首次下载完成后，后续启动会复用 Docker 命名卷。停止服务：

```sh
docker compose -f reranker-compose.yaml down
```

模型卡：[cross-encoder/mmarco-mMiniLMv2-L12-H384-v1](https://huggingface.co/cross-encoder/mmarco-mMiniLMv2-L12-H384-v1)。
