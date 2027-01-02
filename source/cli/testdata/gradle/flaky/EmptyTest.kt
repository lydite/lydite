package probe

import org.junit.jupiter.api.DynamicTest
import org.junit.jupiter.api.TestFactory
import kotlin.test.Test

class EmptyTest {
    @Test
    fun runs() {}

    // Selected by the rerun's filter and reported by neither run.
    @TestFactory
    fun `produces no case`() = emptyList<DynamicTest>()
}
