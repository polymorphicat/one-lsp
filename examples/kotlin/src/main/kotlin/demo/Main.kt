package demo

fun welcome(person: Person): String = Greeter().greet(person)

fun main() {
    val guest = Person("Kotlin")
    println(welcome(guest))
}
