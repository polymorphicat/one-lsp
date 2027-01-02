# 构建项目的导航测试

从 0.19 起，Scala 和 sbt 可在普通会话的 `initializationOptions.languages` 中选用 `scala`。Java、Kotlin、Scala 混合工程传 `["java","kotlin","scala"]`。从 0.29.0 起，省略语言列表会启用所有支持的语言。只读快照只用指定修订中的文件，不执行构建、不读宿主机的 JAR 或 SQLite 缓存。

## 支持范围

| 项目 | 构建文件里的跳转 | 源文件里的跳转与边界 |
| --- | --- | --- |
| Maven | `pom.xml` 中的 `${name}` 到当前 POM 顶层 properties 的唯一声明，字面量 module 到子 POM | Java、Kotlin 和 Scala 共用 JVM 符号。真实导入可区分依赖范围。构建文件跳转未展开父 POM 属性和 profile 覆盖 |
| Gradle Groovy | `include`、`project(':x')`、`includeBuild`、`apply from:`、同脚本任务。模块没有独立脚本时查根脚本中的 `project(':x') { ... }` | 只分析字面量和常见的 `$rootDir/` 前缀，不解释动态 Groovy |
| Gradle Kotlin DSL | 子工程、任务、默认版本目录、测试 API | Java 调 Kotlin 多平台类优先选择 JVM 实现。只有匹配发行包时才能证明测试 API 对应具体 Gradle 版本 |
| sbt | 同一构建里的项目变量和 `dependsOn` 引用，按需读取相邻 `project/` 下的 Scala 文件 | 共享 Java、Scala 的源码导航。暂未从 sbt 导出外部类路径、插件和隐式构建设置 |
| CMake | 同文件的函数、宏和变量，字面量 `include` 和 `add_subdirectory` | C++ 可查头文件、模板、宏、成员和部分重载。可处理明确的预处理条件。完整模板实例化、用户定义的转换和动态生成的 include 路径仍有限制 |

Scala 使用 Tree-sitter。声明、作用域、引用和导入写入可共享的文件记录，原生树在提取后关闭。类与伴生对象分别参与类型和表达式解析。测试覆盖 Scala 2 与 Scala 3 的常见语法，真实 sbt 编译采用 Scala 2.13.16。隐式转换、given、宏、复杂泛型推导、局部 import 和重载选择尚不完整。工作区同名声明不等同于编译器的模块可见性。建议核对返回位置再批量修改。

## 自动化入口

只运行本机进程。Node 直接通过 stdio 或 Unix socket 对 One LSP 发 LSP 请求。扩展测试由 [One Code](https://github.com/polymorphicat/one-code/tree/dev) 单独运行。所有命令都不需要编辑器、显示器、浏览器或扩展宿主。默认任务需要 Go 1.26+、C 编译器、Node.js 22+ 和 npm。构建二进制和协议测试依赖放在临时目录。

```sh
./scripts/test-languages.sh
ONE_LSP_TEST_MEMORY=1 ONE_LSP_TEST_RACE=1 ./scripts/test-languages.sh
```

[混合项目用例](../integration/test/build-navigation.test.js) 在普通工作区与只读快照中分别验证预加载和按需加载，检查定义的 URI、完整 UTF-16 范围和反向引用。普通工作区额外检查 SQLite 跨目录复用、未保存覆盖、关闭恢复和删除。负例包含同名异包、注释、动态路径和条件宏。

### 九个固定版本的真实项目

```sh
./scripts/fetch-build-samples.sh ../build-samples
export ONE_LSP_TEST_BUILD_PROJECTS="$PWD/../build-samples"
./scripts/test-languages.sh
```

下载命令只需执行一次。测试会核对[提交清单](../integration/test/build-projects.json)及工作树状态，在临时副本中读取源码，不执行样例脚本。[调用点清单](../integration/test/build-projects.js)使用上游文件的一基行号，实际协议使用零基行列。日志记录单次跳转耗时、加载文件数、RSS 和 Linux 的进程峰值。Kafka、Spark、Scala 的选定跳转若加载到 100 个文件或更多，测试会失败。此上限不用于全局查引用。

| 仓库 | 主要检查 |
| --- | --- |
| Apache Kafka | Scala 分组导入到 Java，Java 到 Scala，伴生对象重载，Groovy 脚本和集中式子项目 |
| Apache Spark | Java 到 Scala 构造和方法，Maven 属性与子模块 |
| scala/scala | Scala 标准库跨包导入，sbt 项目依赖 |
| Okio | Java 到 Kotlin JVM 实现、KTS 子工程与版本目录 |
| Gson | 多模块 POM、Java 方法 |
| Spring Petclinic 的 Java 与 Kotlin 版 | POM 属性、Gradle Test API、Spring Repository 方法 |
| fmt | CMake 函数和子目录、头文件宏 |
| GoogleTest | 以 googletest 子目录为根，定位模板基类、测试宏和断言宏 |

从 0.22 起，以下两个 fmt 案例同时检查目标范围和反向引用。

- [max_value<int>](https://github.com/fmtlib/fmt/blob/9c5558403cd34cd812b3add6416bd9faec6f6fb6/test/format-test.cc#L1407) 通过宏打开的命名空间定位到 `include/fmt/format.h:1503`。
- [FMT_STRING](https://github.com/fmtlib/fmt/blob/9c5558403cd34cd812b3add6416bd9faec6f6fb6/test/format-test.cc#L2313) 在 C++17 样例中显式指定 `-DFMT_USE_CONSTEVAL=0`，目标是 `include/fmt/format.h` 第 4667 行。C++20 样例指定 `-DFMT_USE_CONSTEVAL=1`，目标是第 4665 行。测试分别验证反向引用。条件未知时应返回空结果。
- GoogleTest 样例用 `-UGTEST_DONT_DEFINE_TEST_F` 启用 `TEST_F`，用 `-DGTEST_DONT_DEFINE_TEST_F=1` 禁用。禁用后，调用处不应跳到宏定义。

[C++ 协议测试](../integration/test/cpp-dispatch.test.js) 在预加载和按需加载两种模式下验证同名接收者、`const` 成员、单参数类模板、重载、条件宏和未保存的头文件变更。在实现处请求跳转时，会按命名空间、所属类、参数类型和限定符寻找唯一可见的头文件声明。复杂转换、无法确定的候选和无效接收者可能没有结果。

### 真实构建与源码包

构建需要可信源码。以下开关相互独立。开启原生导入时会在临时 Git 副本运行项目脚本和插件。Maven 和 Gradle 传入离线参数，运行脚本本身仍需可信。Gradle 和 Maven 的依赖、工具链及插件需事先缓存。sbt 首次运行可能下载工具链和库。

```sh
# Maven profile、Gradle 多模块和自定义 source set
ONE_LSP_TEST_BUILDS=1 ./scripts/test-languages.sh

# 需要上一节的 ONE_LSP_TEST_BUILD_PROJECTS。导入 4 个项目后验证 JAR 和 AAR
ONE_LSP_TEST_IMPORTS=1 ./scripts/test-languages.sh

# 从零编译本仓生成的 sbt、CMake 和 Cargo 工程，再直接查询 LSP
ONE_LSP_TEST_COMPILE=1 ./scripts/test-languages.sh
```

- 导入检查使用 JDK 21、Maven 3.10.2、maven-dependency-plugin 3.9.0、Gradle 9.9.3，另提供 JDK 8、11、17。Okio、Gson 和两个 Spring Petclinic 必须报告真实构建工具、模块、类和归档，静态回退会失败。只编译 Gson 导入所需的上游模块，未运行四个项目的完整上游测试。
- Spring Kotlin 的 Wrapper 指定 9.9.4。设置 `GRADLE_HOME` 指向该版本的二进制发行包，配合 `ONE_LSP_TEST_GRADLE_SDK=1` 与项目清单可强制验证 JAR 签名。未开启严格验证时，日志会区分 SDK 和离线声明。
- [Rust 宏样例](../integration/test/semantic.test.js) 使用 Cargo 和 rustc 离线编译运行包含本地过程宏的工作区，再校验宏、派生方法及同名函数的定义和引用。Go 的重命名和导入编辑应用到临时工作区后通过离线 `go build` 验证。
- [编译样例](../integration/test/compiled-projects.js) 需要 PATH 下的 sbt、cmake、C++ 编译器及构建程序。已使用 sbt 1.10.7、CMake 3.31.6 和 GNU Make。测试检查实际生成的 class 和可执行文件，再核对跨模块 Java ↔ Scala、CMake、C++ 模板和宏的定义与引用。One LSP 自身不调用这些编译器。
- 预先运行 `one-lsp sync-sources .` 后可设 `ONE_LSP_TEST_SOURCES=1` 检查已有依赖源码。设置 `ONE_LSP_TEST_DOWNLOADS=1` 会在独立缓存中联网验证首次点击导入时的源码下载及后续复用。

### 内存与回收

```sh
ONE_LSP_TEST_MEMORY=1 go test -count=1 -v -run '^TestNavigationMemory$' ./internal/server
ONE_LSP_TEST_KAFKA="$PWD/../build-samples/kafka" \
  go test -timeout=300s -count=1 -v -run '^TestKafkaReferenceLifetime$' ./internal/server
```

- 加长模式做 128 轮双会话的共享、编辑、诊断、重命名预览和释放。常驻进程测试另做 100 轮连接，交替关闭和异常断线，要求共享文件引用归零。Go 堆净增长超过 8 MiB 或常驻进程 RSS 增长达到 64 MiB 会报错。
- Kafka 测试在同一测试进程完成三轮初始化、跳转、全库查引用和关闭，核对 Scala 调用点。大查询仍可能加载全部 JVM 源码。关闭后强制 GC 和归还空闲页，比较后续各轮相对首轮的堆与 RSS。它与常驻服务自然回收的采样条件不同。
- 运行竞态检查时不要同时设置 `ONE_LSP_TEST_KAFKA`。竞态检测器会额外分配内存。单次测试通过不能排除更长周期的缓慢泄漏。

#### 关闭大型工程，保留另一个客户端

[常驻服务测试](../integration/test/kafka-service.js)使用[固定版本清单](../integration/test/build-projects.json)中的 Kafka。按上文获取干净的源码后，在 Linux 上从仓库根目录单独运行。

```sh
npm ci --prefix integration
npm run build --prefix integration
ONE_LSP_TEST_KAFKA="$PWD/../build-samples/kafka" \
  node --test integration/test/kafka-service.js
```

A 打开 Kafka 和小工程 Y，B 保持 Y、Z 打开。A 从 Scala 跳到 Java 并查全库引用，随后分别以正常关闭、断开套接字、所属进程退出三种方式离开。每轮结束，原服务必须只保留 B 使用的两个文件，B 仍能在两个工程里跳转。B 退出后，驻留文件数应归零，服务应在空闲超时后退出。

测试开启内存采样，由服务自行触发回收。分别记录服务的 RSS 和上次 GC 后存活的 Go 堆，不计客户端。断开 2 秒后，一旦文件计数和 GC 次数确认回收已发生，保留第一次采样。GC 结束时系统可能还在收回内存页，因此再过 2 秒才判断 RSS 和存活堆是否下降。两次采样必须在断开后 15 秒内完成，采样时间不依赖内存下降幅度。设置 `ONE_LSP_TEST_KAFKA_CYCLES=5` 可连续运行五组三种断开方式，共 15 轮。后续各轮相对首轮释放后的读数，允许 Go 存活堆多 8 MiB、RSS 多 64 MiB。要测试已构建的版本，设置 `LSP_BINARY` 为绝对路径并略过构建步骤。
