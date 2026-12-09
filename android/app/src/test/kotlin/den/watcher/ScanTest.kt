package den.watcher

import android.Manifest
import android.app.Activity
import android.content.Intent
import android.widget.Button
import com.journeyapps.barcodescanner.CaptureActivity
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class ScanTest {
    @Test
    fun scanOpensTheScannerAndItAsksForTheCamera() {
        val settings = Robolectric.buildActivity(SettingsActivity::class.java).setup()
        try {
            settings.get().findViewById<Button>(R.id.scan).performClick()
            val intent = shadowOf(settings.get()).nextStartedActivityForResult.intent
            assertEquals(CaptureActivity::class.java.name, intent.component?.className)
            // The scanner checks and asks for the camera with androidx.core, which
            // its library does not bring along: without it the app crashed here.
            val scanner = Robolectric.buildActivity(CaptureActivity::class.java, intent).setup()
            try {
                val asked = shadowOf(scanner.get()).lastRequestedPermission
                assertTrue(asked.requestedPermissions.contains(Manifest.permission.CAMERA))
            } finally {
                scanner.pause().stop().destroy()
            }
            // The scanner's answer saves the hub's address from the code.
            shadowOf(settings.get()).receiveResult(
                intent,
                Activity.RESULT_OK,
                Intent().putExtra("SCAN_RESULT", "http://192.168.1.20:9393/"),
            )
            assertEquals("192.168.1.20:9393", Settings(settings.get()).hubAddress)
        } finally {
            settings.pause().stop().destroy()
        }
    }
}
