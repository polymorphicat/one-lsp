# Kotlin 与 Java 互调

在 VS Code 里单独打开这个目录。用 One LSP 浏览源码无需先运行 Gradle。

1. 打开 `src/main/kotlin/demo/Main.kt`，确认底栏显示 One LSP 已解析。悬停或点击状态项可以查看文件版本、索引数量、服务端进程号和内存占用。
2. 在 `Greeter().greet(person)` 的 `greet` 上按 F12，跳到 Java 的 `Greeter.greet`。
3. 在 Java 的 `person.getName()` 上按 F12，跳回 Kotlin 的 `Person.name`。
4. 回到 `Main.kt`，在函数声明 `welcome` 上按 Shift+F12，查看主程序和测试中的引用。
5. 打开 `build.gradle.kts`，底栏会切换到 Gradle KTS 的索引占用估算。点击 One LSP 查看各语言明细和进程 RSS。
6. 在 `tasks.test` 块中的 `useJUnitPlatform()` 上按 F12 或 ⌘ 单击。可以看到 Gradle 的 `Test.java` 源码或方法签名。未安装 Gradle 时会显示离线 API 声明。
7. 在 `libs.plugins.kotlin.jvm` 或 `libs.kotlin.test` 上按 F12，跳到 `gradle/libs.versions.toml`。在 `kotlin-test` 键上按 Shift+F12 查找脚本引用。回到构建脚本，输入 `libs.` 可查看补全。
8. 在可信工作区打开 `src/test/kotlin/demo/GreeterTest.kt`，在 `import kotlin.test.Test` 上按 F12 查看 JUnit 5 类型别名，在 `import kotlin.test.assertEquals` 上按 F12 选择三个重载。从 Core 0.13.2 开始，默认会按需下载本示例用到的公开依赖与源码。

在本目录使用 JDK 17+ 和 Gradle 8.14+ 或 9.x 运行测试和示例。

```sh
gradle test run
```

成功时程序会打印 `Hello, Kotlin!`。首次构建会下载 Kotlin 插件、标准库和测试依赖。如果需要跳转到依赖里的类型，可在信任项目后执行 **One LSP: Import Maven or Gradle Build** 并选择 Gradle。
