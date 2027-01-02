package probe

import java.io.File
import kotlin.test.Test
import kotlin.test.assertTrue

// Passes in the run that finds no marker and fails in every later one, so the
// disagreement is certain.
class FlakyTest {
    @Test
    fun `passes once`() = assertTrue(File("build/flaky-marker").createNewFile())
}
