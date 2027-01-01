import art.Pen
import art.Red

plugins { java }

fun blend(brush: Pen): Int {
    val x = brush.draw(1)
    return x + brush.draw(2)
}

tasks.test {
    useJUnitPlatform()
    doLast { println(blend(Red())) }
}
