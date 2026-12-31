package probe

import kotlin.test.Test
import kotlin.test.assertEquals

class CalculatorTest {
    @Test
    fun `names the sign of a number`() {
        assertEquals("positive", sign(1))
        assertEquals("not positive", sign(-1))
    }
}
