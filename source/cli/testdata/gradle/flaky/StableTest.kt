package probe

import org.junit.jupiter.api.DisplayName
import org.junit.jupiter.api.Nested
import org.junit.jupiter.api.RepeatedTest
import kotlin.test.Test
import kotlin.test.assertEquals

// Every way a report can name a test other than by its method.
class StableTest {
    @Test
    fun `names a sign`() = assertEquals("positive", sign(1))

    @Test
    @DisplayName("shown under another name")
    fun displayed() = assertEquals("positive", sign(2))

    @RepeatedTest(2)
    fun repeated() = assertEquals("positive", sign(3))

    @Nested
    inner class Inner {
        @Test
        fun `names a sign`() = assertEquals("not positive", sign(-1))
    }
}
