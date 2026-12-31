@file:JvmName("TextLibrary")
package library

typealias Labels = List<String?>
data class Record<T : CharSequence>(val title: T, var labels: List<T?>)
fun String.label(prefix: String = "item"): String? = prefix + this
@JvmName("transformValues")
fun <T : CharSequence> transform(values: List<T?>, fallback: T? = null): Map<String, T?> = emptyMap()
suspend fun fetch(key: String): String? = null
fun record(): Record<String> = Record("demo", emptyList())
