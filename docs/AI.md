# 联网研究与结果校验

[返回首页](../README.md) · [完整提示词](../app/internal/research/prompt.txt) · [模型说明](MODEL.md)

## 开始一次研究

1. 在「设置 → AI 服务」选择服务，填写自己有权使用的 API 密钥。只有密钥所属账号、模型和地域都允许相应工具时才能使用。请先查看服务商计费规则。
2. 订阅真实股票，等到最近七天文件和报价就绪。点击「联网研究」。可逐页查看接收地址、完整研究提示词、文件区间和实际文件内容。若不希望发送，直接取消即可。
3. 点击「发送并研究」后可以切换股票。当前股票将显示进度和停止按钮。联网研究的等待上限为 5 分钟。取消正在进行的请求、服务超时或结果校验失败时，服务商可能已经计费。
4. 返回「AI 研究」，核对公司、集团、行业和市场四部分及其来源。可按股票关闭「将有效研究用于这只股票的预测」，关闭期间保留文字和来源，本地概率继续计算。

研究开始前客户端会读取磁盘上的 `week.json` 并与内存中的同股记录比对。预览固定当时的字节和配置，最多保留 5 分钟，确认一次即失效。期间即使行情刷新，提交的仍是预览中显示的文件。接口还会收到必要的传输指令、搜索参数、输出约束和用于鉴权的 HTTP 请求头。随后更新报价不会自动调用研究服务。修正只在相同报价日和原有效期内使用。例如周一开盘前以周五收盘价做的研究，以周一收盘为目标。第一笔周一报价对应周二收盘，旧研究将停用。实际交易日会根据休市情况顺延。

## 服务设置

| 服务 | 默认模型 | 需要的能力 |
| --- | --- | --- |
| 阿里云百炼 | `qwen-plus` | 原生文本生成、思考模式、强制搜索、SSE 增量内容与搜索来源 |
| OpenAI | `gpt-5.4-mini` | Responses、输入文件、推理、网页搜索、来源与严格 JSON Schema |
| 自定义 Responses | 自行填写 | 同上，须使用受信任的 HTTPS 基础地址 |

**阿里云百炼。** 默认基础地址为 `https://dashscope.aliyuncs.com/api/v1`，也支持形如 `https://<工作空间>.<地域>.maas.aliyuncs.com/api/v1` 的百炼业务空间地址。按[地域与接入地址文档](https://help.aliyun.com/zh/model-studio/regions)核对密钥适用的地域。客户端在基础地址后拼接 `/services/aigc/text-generation/generation`，将完整 JSON 作为用户消息的正文发送。采用[原生接口](https://help.aliyun.com/zh/model-studio/qwen-api-via-dashscope)与[联网搜索](https://help.aliyun.com/zh/model-studio/web-search/)，要求 `enable_thinking`、`enable_search`、`forced_search`、`enable_source` 和 `search_strategy=max`。读取最终答案的增量片段和 `output.search_info.search_results`，不保存推理过程。通过提示词约束 JSON 并用本地解析器复核。

**OpenAI。** 使用 `https://api.openai.com/v1/responses`。以 [input_file](https://developers.openai.com/api/docs/guides/file-inputs) 传入原始 JSON 的 Base64 编码。要求高推理投入、[web_search](https://developers.openai.com/api/docs/guides/tools-web-search)、最多 5 次工具调用、返回搜索来源、[严格结构化输出](https://developers.openai.com/api/docs/guides/structured-outputs)，并设置 `store=false`。请核对[模型能力](https://developers.openai.com/api/docs/models/gpt-5.4-mini)与账号权限。该参数不承诺服务商完全不留存数据。

**自定义服务。** 请填写基础地址，如 `https://api.example.com/v1`。客户端会自行追加 `/responses`。服务端需正确实现上述文件、搜索、来源、推理和 JSON 协议。只支持聊天补全、只返回一段文字或无法提供搜索元数据的服务不兼容。更改服务商或地址后需要重新填写该服务的密钥。不要把官方服务密钥交给不受信任的中转。

## 传给云端的任务

[提示词](../app/internal/research/prompt.txt)前面会加入具体股票代码、行情简称、北京时间截止点、记录区间、基准报价与对应目标收盘日。要求模型识别证券主体并实际检索公告、财务变化、控股股东和集团、行业与上下游、同业、监管政策、大盘风险偏好、流动性和宏观条件。要求区分事实、预期和传言，检查发布时间、正反证据、可能已反映在股价里的消息，指出哪些条件会使结论失效。缺乏资料时标明未核实。

模型只能返回一个 JSON 对象。客户端屏蔽多余字段、重复键、非数字值、缺项、空文本、代码不匹配和超范围分值。模型的“我搜索过”不足以证明联网，还必须取得供应商返回的搜索元数据和至少一个合格来源链接。

| 字段 | 类型与含义 |
| --- | --- |
| `symbol` | 与请求完全一致的交易所前缀和代码 |
| `summary` | 主要结论和出处 |
| `companyView`、`groupView`、`industryView`、`marketView` | 四个维度的事实、时间、来源与预期解释 |
| `catalyst`、`riskNote`、`uncertainty`、`invalidation` | 催化与反证、风险、未确认信息、失效条件 |
| `company`、`group`、`industry`、`market` | −1 至 1 的净方向分值，无可靠证据时取 0 |
| `surprise` | −1 至 1 的超预期或低于预期程度 |
| `pricedIn`、`confidence`、`risk` | 0 至 1 的已计价比例、证据可信度和事件风险估计 |
| `validHours` | 1 至 48 的整数，实际使用时间还受用户设置限制 |

服务商链接会在系统默认浏览器打开。搜索记录说明服务商返回了哪些来源，不能证明每条文字都正确或来自独立报道。请以公司和交易所原文为准。不同服务商可能更改工具、模型与计费方式。本版本使用模拟 HTTP 和流式响应测试协议，没有用真实付费账号完成端到端研究。

## 遇到错误

- 拒绝访问时，核对地域、服务地址、密钥和模型授权。限流时先看额度，客户端不会自行重发。
- 没有来源或 JSON 不符合约定时，本次响应不会加入模型。上一次仍然有效的研究可以继续参与，页面会显示状态。
- 预览已过期、跨交易日或行情文件被改动时，刷新行情后重新预览。
- 如果授权规则不允许把行情转发给第三方，保留本地模式即可。公开行情服务会收到查询所需的证券代码。

实现和测试见[客户端](../app/internal/research/client.go)、[解析与校验](../app/internal/research/research.go)及[协议测试](../app/internal/research/client_test.go)。
