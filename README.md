# TrendPulse - 趋势分析引擎

> TikTok 趋势预测仪表盘后端引擎 MVP

## 架构说明

### 分层架构

项目采用 Clean Architecture 风格的分层设计，各层职责清晰、边界明确：

```
┌─────────────────────────────────────────────┐
│              API Layer (internal/api)        │
│  chi Router + Handlers + 统一 JSON 响应格式    │
├─────────────────────────────────────────────┤
│           Service Layer (internal/service)   │
│  业务逻辑编排：数据接入 → 分析 → 存储           │
├──────────────┬──────────────────────────────┤
│  Analyzer    │   Ingestor (internal/ingestor)│
│  分析引擎     │   SignalSource 接口抽象        │
│  - 生命周期分类│   - MockSource (种子数据)      │
│  - 爆发概率   │   - 可扩展: IGReelsSource 等   │
├──────────────┴──────────────────────────────┤
│        Repository (internal/repository)      │
│        SQLite 数据访问层                      │
└─────────────────────────────────────────────┘
```

### 各层职责

| 层 | 职责 | 关键设计 |
|---|------|---------|
| **API Layer** | HTTP 路由、请求解析、响应格式化 | chi 路由 + 统一 `APIResponse` + 请求超时中间件 |
| **Service Layer** | 业务编排、事务协调 | Context 透传 + 幂等初始化 + 健康检查 |
| **Ingestor** | 数据接入抽象 | `SignalSource` 接口，新增数据源只需实现接口 |
| **Analyzer** | 趋势分析算法 | 全配置驱动，无魔法数字，输入 slice 不修改 |
| **Repository** | 数据持久化 | SQLite + UNIQUE 约束防重复 + 复合索引优化 |

### 可扩展性设计

新增数据源（如 Instagram Reels）只需实现 `SignalSource` 接口：

```go
type SignalSource interface {
    Name() string
    FetchTrends(ctx context.Context) ([]models.Trend, error)
    FetchSignals(ctx context.Context, trendID string) ([]models.SignalDataPoint, error)
}
```

通过依赖注入注册到 Ingestor，**无需修改分析层或 API 层代码**（开闭原则）。

---

## 评分算法说明

### 1. 生命周期分类

基于 **增长率 (Growth Rate)** 和 **速度/加速度 (Velocity)** 两个信号维度：

| 阶段 | 判定条件 |
|------|---------|
| **Declining (衰退期)** | 增长率 < 0 |
| **Emerging (萌芽期)** | 0 ≤ 增长率 < 10% |
| **Rising (上升期)** | 增长率 ≥ 10%，且加速度 ≥ -0.5 |
| **Peaking (高峰期)** | 增长率 ≥ 25%，且加速度 < -0.5（增长明显放缓） |

**增长率计算**：取最近 6 小时信号均值与之前时段均值的比值变化。
**速度计算**：将信号序列分为前后两半，分别计算增长率，差值即为加速度。正值表示加速，负值表示减速。

### 2. 爆发概率评分 (0-100)

采用加权综合评分模型：

```
BurstScore = (w₁ × GrowthNorm + w₂ × CreatorDiversity + w₃ × VelocityNorm) × 100
```

| 维度 | 权重 | 计算方式 |
|------|------|---------|
| **增长率** | 40% | Sigmoid 归一化：`1/(1+e^(-10×(x-0.5)))`，将增长率映射到 [0,1] |
| **创作者多样性** | 35% | 近期 vs 早期创作者数量增长率，clamp 到 [0,1] |
| **速度/加速度** | 25% | 线性映射：`(velocity + 1) / 2`，将 [-1,1] 映射到 [0,1] |

**设计思路**：
- 增长率权重最高（40%），因为趋势爆发的核心信号是使用量的快速上升
- 创作者多样性（35%）反映趋势的扩散广度，避免单一账号刷量导致的误判
- 速度（25%）捕捉趋势的加速度，区分"稳定增长"和"爆发式增长"
- Sigmoid 归一化使中等增长率产生明显的分数差异，增强区分度

**配置化**：所有权重和阈值均在 `config.yaml` 中管理，无魔法数字。

---

## 本地启动指南

### 前置条件

- Go 1.22+
- 无需 Docker，无需外部数据库

### 快速启动

```bash
# 1. 下载依赖
go mod tidy

# 2. 启动服务（首次自动初始化，后续跳过）
go run ./cmd/server/

# 强制重新导入数据
go run ./cmd/server/ --force-ingest

# 或编译后运行
go build -o trendpulse ./cmd/server/
./trendpulse
```

**幂等启动**：首次启动自动导入数据并分析；后续启动跳过 ingest，避免重复插入。使用 `--force-ingest` 可强制重新导入。

服务启动后监听 `http://localhost:8080`。

### API 接口

| 接口 | 方法 | 功能 |
|------|------|------|
| `/health` | GET | 健康检查（数据库连通性） |
| `/trends` | GET | 趋势列表，支持 `?stage=emerging|rising|peaking|declining` 筛选 |
| `/trends/{id}` | GET | 趋势详情（含信号历史和评分结果） |
| `/trends/rising` | GET | 爆发概率 Top N 趋势，支持 `?limit=5`（上限 100） |

### 示例请求

```bash
# 健康检查
curl http://localhost:8080/health

# 获取所有趋势
curl http://localhost:8080/trends

# 按生命周期筛选
curl "http://localhost:8080/trends?stage=rising"

# 获取趋势详情
curl http://localhost:8080/trends/trend_001

# 获取 Top 5 爆发趋势
curl "http://localhost:8080/trends/rising?limit=5"
```

### 统一响应格式

```json
{
    "code": 200,
    "message": "OK",
    "data": { ... }
}
```

错误响应：

```json
{
    "code": 404,
    "message": "trend not found: trend_999"
}
```

### 运行测试

```bash
go test ./internal/analyzer/ -v -count=1
```

---

## 架构决策与权衡

| 决策 | 选择 | 理由 |
|------|------|------|
| 数据库 | SQLite | 零配置本地演示，生产环境可平滑替换为 MySQL/PostgreSQL |
| 路由 | chi | 轻量、无侵入，比 go-zero 更适合 MVP 场景 |
| 启动策略 | 幂等检查 + 跳过 | 避免重复插入，`--force-ingest` 支持强制刷新 |
| 防重复 | UNIQUE(trend_id, timestamp) + INSERT OR IGNORE | 数据库层面保证幂等性 |
| Context 透传 | handler → service → repository | 支持请求取消、超时控制、链路追踪 |
| 算法配置化 | 全量 config.yaml | 无魔法数字，A/B 测试时可直接调参 |

## 如果时间更充裕，我会如何改进

### 1. 数据存储升级
- **引入 Redis 缓存层**：对 `/trends/rising` 等热点接口增加缓存，降低数据库压力（参考我在 SolarAsyncFlow 项目中将 QPS 从 500 提升至 2000+ 的经验）
- **时序数据库**：信号数据具有时序特征，可考虑使用 TimescaleDB 或 InfluxDB 优化时间范围查询

### 2. 分析算法增强
- **多信号源融合**：接入评论数、分享数、完播率等更多信号维度
- **动态权重调整**：根据历史预测准确率自动调整评分权重
- **异常检测**：识别刷量/机器人行为，排除异常信号
- **引入轻量 ML 模型**：在启发式算法基础上，使用孤立森林等无监督算法辅助异常趋势检测

### 3. 工程化提升
- **Docker + Docker Compose**：容器化部署，一键启动
- **Prometheus + Grafana**：接口延迟、QPS、错误率等可观测性指标
- **CI/CD Pipeline**：自动化测试、lint、构建
- **API 文档**：集成 Swagger/OpenAPI 自动生成接口文档

### 4. 架构演进
- **消息队列异步化**：数据接入和分析解耦，通过 Kafka/RabbitMQ 异步处理（参考 SolarAsyncFlow 项目的 Worker-FlowServer 架构）
- **微服务拆分**：将接入层、分析层、API 层拆分为独立服务，通过 gRPC 通信
- **多租户支持**：增加认证授权、数据隔离

---

## 项目结构

```
trendpulse/
├── cmd/server/main.go              # 入口：启动 HTTP 服务
├── internal/
│   ├── api/                        # HTTP 层
│   │   ├── handler.go              # 路由注册 + 请求处理
│   │   └── response.go             # 统一 JSON 响应格式
│   ├── service/                    # 业务编排层
│   │   └── trend_service.go        # 数据接入 → 分析 → 存储
│   ├── analyzer/                   # 分析引擎
│   │   ├── analyzer.go             # 生命周期分类 + 爆发概率算法
│   │   └── analyzer_test.go        # Table-Driven 单元测试
│   ├── ingestor/                   # 数据接入层
│   │   ├── ingestor.go             # Ingestor + SignalSource 接口
│   │   └── mock_source.go          # Mock 数据源 + 种子数据生成
│   ├── repository/                 # 数据访问层
│   │   └── repository.go           # SQLite CRUD 操作
│   └── config/                     # 配置管理
│       └── config.go               # YAML 配置加载
├── pkg/models/                     # 数据模型定义
│   └── models.go
├── seeds/                          # 种子数据（自动生成）
│   └── data.json
├── config.yaml                     # 配置文件（权重/阈值）
├── schema.sql                      # 数据库建表语句
├── go.mod
└── README.md
```
