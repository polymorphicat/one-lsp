package demo

import kotlin.test.Test
import kotlin.test.assertEquals

class GreeterTest {
    @Test
    fun greetsTheNamedGuest() {
        assertEquals("Hello, Ada!", welcome(Person("Ada")))
    }
}
