package den.watcher

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class DayTest {
    @Test
    fun countsTodaysStepsOnly() {
        assertNull(Day.stepsOf(null, 20_000))
        assertEquals(6_412L, Day.stepsOf(StepCount(20_000, 6_412, 90_000), 20_000))
        // The recorder has not counted since yesterday.
        assertEquals(0L, Day.stepsOf(StepCount(19_999, 8_000, 90_000), 20_000))
    }

    @Test
    fun addsUpTheScreenTimeAndCountsTheUnlocks() {
        val uses = listOf(
            AppUse("", 1_000, 0),
            AppUse("org.example.maps", 2_000, 600_000),
            AppUse("", 900_000, 0),
            AppUse("org.example.chat", 1_000_000, 120_000),
        )
        assertEquals(720_000L to 2, Day.screenOf(uses))
        assertEquals(0L to 0, Day.screenOf(emptyList()))
    }
}
