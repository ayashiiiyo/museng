package app.museng.chat

import android.app.Activity
import android.app.AlertDialog
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.content.SharedPreferences
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.net.Uri
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.provider.OpenableColumns
import android.text.InputType
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.view.inputmethod.EditorInfo
import android.widget.BaseAdapter
import android.widget.CheckBox
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.HorizontalScrollView
import android.widget.LinearLayout
import android.widget.ListView
import android.widget.ScrollView
import android.widget.TextView
import android.widget.Toast
import org.json.JSONArray
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.concurrent.Executors
import kotlin.math.max

private val BG = 0xFF0C0C0C.toInt()
private val PANEL = 0xFF141414.toInt()
private val BORDER = 0xFF2A2A2A.toInt()
private val TEXT = 0xFFEDEDED.toInt()
private val MUTED = 0xFF8A8A8A.toInt()
private val EMOJIS = arrayOf("👍", "❤️", "🔥", "😂", "🎉", "👀", "✅", "🙏")

@Suppress("DEPRECATION", "OVERRIDE_DEPRECATION")
class MainActivity : Activity() {
    private lateinit var prefs: SharedPreferences
    private lateinit var root: FrameLayout
    private var api: Api? = null
    private var me: Member? = null
    private var rooms: List<Room> = emptyList()
    private var members: List<Member> = emptyList()
    private var messages: List<ChatMessage> = emptyList()
    private var currentRoomId = 0L
    private var replyId = 0L
    @Volatile private var seq = 0L
    private var loggedIn = false
    @Volatile private var streaming = false
    @Volatile private var streamConn: HttpURLConnection? = null
    private var streamThread: Thread? = null
    private val executor = Executors.newSingleThreadExecutor()
    private val handler = Handler(Looper.getMainLooper())

    private var listView: ListView? = null
    private var adapter: MessageAdapter? = null
    private var roomTitle: TextView? = null
    private var statusView: TextView? = null
    private var input: EditText? = null
    private var replyBar: TextView? = null

    private fun dp(value: Int): Int = (value * resources.displayMetrics.density).toInt()

    private fun ui(block: () -> Unit) {
        handler.post(block)
    }

    private fun toast(message: String) {
        Toast.makeText(this, message, Toast.LENGTH_SHORT).show()
    }

    private fun bg(task: () -> Unit, onError: ((String) -> Unit)? = null) {
        executor.execute {
            try {
                task()
            } catch (e: Exception) {
                val message = e.message ?: "Terjadi kesalahan"
                ui { if (onError != null) onError(message) else toast(message) }
            }
        }
    }

    private fun tv(text: String, size: Float, color: Int, bold: Boolean = false): TextView {
        val view = TextView(this)
        view.text = text
        view.textSize = size
        view.setTextColor(color)
        if (bold) view.setTypeface(Typeface.DEFAULT, Typeface.BOLD)
        return view
    }

    private fun field(hint: String): EditText {
        val view = EditText(this)
        view.hint = hint
        view.inputType = InputType.TYPE_CLASS_TEXT
        view.textSize = 14f
        view.setTextColor(TEXT)
        view.setHintTextColor(MUTED)
        view.setSingleLine(true)
        view.setPadding(dp(12), dp(11), dp(12), dp(11))
        view.background = GradientDrawable().apply {
            setColor(PANEL)
            setStroke(dp(1), BORDER)
            cornerRadius = dp(10).toFloat()
        }
        return view
    }

    private fun action(label: String, onClick: () -> Unit): TextView {
        val view = TextView(this)
        view.text = label
        view.textSize = 12f
        view.setTextColor(TEXT)
        view.gravity = Gravity.CENTER
        view.setPadding(dp(12), dp(8), dp(12), dp(8))
        view.background = GradientDrawable().apply {
            setColor(PANEL)
            setStroke(dp(1), BORDER)
            cornerRadius = dp(8).toFloat()
        }
        view.setOnClickListener { onClick() }
        return view
    }

    private fun primary(label: String, onClick: () -> Unit): TextView {
        val view = TextView(this)
        view.text = label
        view.textSize = 14f
        view.setTextColor(BG)
        view.setTypeface(Typeface.DEFAULT, Typeface.BOLD)
        view.gravity = Gravity.CENTER
        view.setPadding(dp(14), dp(11), dp(14), dp(11))
        view.background = GradientDrawable().apply {
            setColor(TEXT)
            cornerRadius = dp(10).toFloat()
        }
        view.setOnClickListener { onClick() }
        return view
    }

    private fun margin(params: LinearLayout.LayoutParams, start: Int = 0, end: Int = 0, top: Int = 0): LinearLayout.LayoutParams {
        params.marginStart = dp(start)
        params.marginEnd = dp(end)
        params.topMargin = dp(top)
        return params
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        prefs = getSharedPreferences("museng", Context.MODE_PRIVATE)
        root = FrameLayout(this)
        root.setBackgroundColor(BG)
        setContentView(root)
        showSetup()
    }

    private fun normalizeUrl(raw: String): String {
        var value = raw.trim()
        if (value.isEmpty()) return ""
        if (!value.startsWith("http://") && !value.startsWith("https://")) value = "http://$value"
        return value.trimEnd('/')
    }

    private fun saveSession(url: String, token: String) {
        prefs.edit().putString("url", url).putString("token", token).apply()
    }

    private fun showSetup() {
        root.removeAllViews()
        val scroll = ScrollView(this)
        val column = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(20), dp(48), dp(20), dp(24))
        }
        scroll.addView(column)

        column.addView(tv("museng", 30f, TEXT, true))
        column.addView(tv("CHAT LOKAL · TANPA DATABASE", 11f, MUTED).apply { setPadding(0, dp(4), 0, dp(24)) })

        val urlField = field("http://192.168.1.10:8787")
        urlField.setText(prefs.getString("url", "") ?: "")
        column.addView(tv("ALAMAT SERVER", 10f, MUTED).apply { setPadding(dp(2), 0, 0, dp(6)) })
        column.addView(urlField)

        val nameField = field("Nama admin")
        nameField.layoutParams = margin(LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT), top = 14)
        nameField.visibility = View.GONE
        column.addView(nameField)

        val tokenField = field("Token anggota")
        val tokenParams = margin(LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT), top = 14)
        tokenField.layoutParams = tokenParams
        tokenField.visibility = View.GONE
        column.addView(tokenField)

        val status = tv("Masukkan alamat server museng", 12f, MUTED).apply { setPadding(dp(2), dp(14), 0, dp(14)) }
        column.addView(status)

        var mode = "check"
        lateinit var submit: TextView
        submit = primary("Lanjut") {
            val url = normalizeUrl(urlField.text.toString())
            if (url.isEmpty()) {
                status.text = "Alamat server wajib diisi"
                return@primary
            }
            when (mode) {
                "check" -> {
                    status.text = "Memeriksa server..."
                    bg({
                        val info = Api(url, "").request("GET", "/api/info")
                        val setup = info.optBoolean("setup", false)
                        ui {
                            urlField.setText(url)
                            mode = if (setup) "setup" else "login"
                            if (setup) {
                                nameField.visibility = View.VISIBLE
                                tokenField.visibility = View.GONE
                                submit.text = "Buat admin"
                                status.text = "Server baru · buat akun admin pertama"
                            } else {
                                nameField.visibility = View.GONE
                                tokenField.visibility = View.VISIBLE
                                submit.text = "Masuk"
                                status.text = "Server siap · masukkan token anggota"
                            }
                        }
                    }, { message -> status.text = message })
                }
                "setup" -> {
                    val name = nameField.text.toString().trim()
                    if (name.isEmpty()) {
                        status.text = "Nama admin wajib diisi"
                        return@primary
                    }
                    status.text = "Menyiapkan server..."
                    bg({
                        val result = Api(url, "").request("POST", "/api/setup", JSONObject().put("name", name))
                        val token = result.optString("token")
                        val member = result.optJSONObject("member")?.let { parseMember(it) }
                        saveSession(url, token)
                        ui {
                            api = Api(url, token)
                            me = member
                            enterMain()
                        }
                    }, { message -> status.text = message })
                }
                else -> {
                    val token = tokenField.text.toString().trim()
                    if (token.isEmpty()) {
                        status.text = "Token wajib diisi"
                        return@primary
                    }
                    status.text = "Masuk..."
                    bg({
                        val client = Api(url, token)
                        client.request("GET", "/api/state")
                        saveSession(url, token)
                        ui {
                            api = client
                            enterMain()
                        }
                    }, { message -> status.text = message })
                }
            }
        }
        column.addView(submit)
        column.addView(tv("Data tersimpan lokal di server. Token hanya disimpan di perangkat ini.", 11f, MUTED).apply { setPadding(0, dp(16), 0, 0) })
        root.addView(scroll)
    }

    private fun enterMain() {
        loggedIn = true
        replyId = 0L
        currentRoomId = 0L
        seq = 0L
        showMain()
        refreshState()
        startStream()
    }

    private fun showMain() {
        root.removeAllViews()
        val column = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundColor(BG)
        }
        val top = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(16), dp(14), dp(16), dp(8))
        }
        roomTitle = tv("museng", 18f, TEXT, true)
        statusView = tv("", 11f, MUTED).apply { setPadding(0, dp(2), 0, dp(10)) }
        top.addView(roomTitle)
        top.addView(statusView)
        val bar = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
        val actions = listOf(
            "Ruang" to { showRooms() },
            "Cari" to { showSearch() },
            "Anggota" to { showMembers() },
            "Server" to { confirmChangeServer() }
        )
        actions.forEachIndexed { index, pair ->
            val button = action(pair.first, pair.second)
            bar.addView(button, margin(LinearLayout.LayoutParams(LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT), end = if (index < actions.size - 1) 8 else 0))
        }
        val scrollBar = HorizontalScrollView(this).apply { isHorizontalScrollBarEnabled = false }
        scrollBar.addView(bar)
        top.addView(scrollBar)
        column.addView(top)

        replyBar = tv("", 12f, MUTED).apply {
            visibility = View.GONE
            setPadding(dp(16), dp(6), dp(16), dp(6))
            setOnClickListener { clearReply() }
        }
        column.addView(replyBar)

        adapter = MessageAdapter()
        listView = ListView(this).apply {
            divider = null
            setBackgroundColor(BG)
            setPadding(dp(12), 0, dp(12), 0)
            clipToPadding = false
            adapter = this@MainActivity.adapter
            setOnItemClickListener { _, _, position, _ -> messages.getOrNull(position)?.let { showMessageMenu(it) } }
            setOnItemLongClickListener { _, _, position, _ ->
                messages.getOrNull(position)?.let { showMessageMenu(it) }
                true
            }
        }
        column.addView(listView, LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, 0, 1f))

        val composer = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(dp(12), dp(8), dp(12), dp(10))
        }
        input = field("Tulis pesan").apply {
            imeOptions = EditorInfo.IME_ACTION_SEND
            setOnEditorActionListener { _, actionId, _ ->
                if (actionId == EditorInfo.IME_ACTION_SEND) {
                    sendCurrent()
                    true
                } else false
            }
        }
        composer.addView(input, LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f))
        composer.addView(action("File") { pickFile() }, margin(LinearLayout.LayoutParams(LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT), start = 8))
        composer.addView(primary("Kirim") { sendCurrent() }, margin(LinearLayout.LayoutParams(LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT), start = 8))
        column.addView(composer)
        root.addView(column)
    }

    private fun renderHeader() {
        val room = rooms.firstOrNull { it.id == currentRoomId }
        roomTitle?.text = room?.let { if (it.topic.isNotBlank()) "${it.name} · ${it.topic}" else it.name } ?: "museng"
        val online = members.count { it.online }
        val mine = me
        statusView?.text = if (mine != null) "${mine.name} · ${mine.role} · $online online" else ""
    }

    private fun refreshState() {
        val client = api ?: return
        bg({
            val state = client.request("GET", "/api/state")
            val newMe = state.optJSONObject("me")?.let { parseMember(it) }
            val newRooms = ArrayList<Room>()
            state.optJSONArray("rooms")?.let { array ->
                for (i in 0 until array.length()) array.optJSONObject(i)?.let { newRooms.add(parseRoom(it)) }
            }
            val newMembers = ArrayList<Member>()
            state.optJSONArray("members")?.let { array ->
                for (i in 0 until array.length()) array.optJSONObject(i)?.let { newMembers.add(parseMember(it)) }
            }
            val serverSeq = state.optLong("seq", 0L)
            ui {
                if (api !== client) return@ui
                if (newMe != null) me = newMe
                rooms = newRooms
                members = newMembers
                if (serverSeq > seq) seq = serverSeq
                renderHeader()
                if (currentRoomId == 0L) {
                    rooms.firstOrNull()?.let { switchRoom(it.id) }
                } else if (rooms.none { it.id == currentRoomId }) {
                    currentRoomId = 0L
                    messages = emptyList()
                    adapter?.notifyDataSetChanged()
                    rooms.firstOrNull()?.let { switchRoom(it.id) }
                }
            }
        })
    }

    private fun switchRoom(id: Long) {
        if (currentRoomId != id) {
            currentRoomId = id
            messages = emptyList()
            adapter?.notifyDataSetChanged()
            input?.setText("")
            clearReply()
        }
        renderHeader()
        loadMessages(id)
    }

    private fun loadMessages(roomId: Long) {
        val client = api ?: return
        bg({
            val result = client.request("GET", "/api/rooms/$roomId/messages?limit=100")
            val list = parseMessages(result)
            ui {
                if (currentRoomId != roomId) return@ui
                messages = list
                adapter?.notifyDataSetChanged()
                scrollToBottom()
                renderHeader()
            }
            val last = list.maxOfOrNull { it.id } ?: 0L
            if (last > 0) {
                try {
                    client.request("POST", "/api/reads", JSONObject().put("room_id", roomId).put("last_id", last))
                } catch (_: Exception) {
                }
                ui {
                    rooms = rooms.map { if (it.id == roomId && it.unread > 0) it.copy(unread = 0) else it }
                    renderHeader()
                }
            }
        })
    }

    private fun scrollToBottom() {
        val view = listView ?: return
        view.post { view.setSelection(max(0, (adapter?.count ?: 1) - 1)) }
    }

    private fun markRead(roomId: Long, lastId: Long) {
        val client = api ?: return
        if (roomId == 0L || lastId <= 0L) return
        bg({
            try {
                client.request("POST", "/api/reads", JSONObject().put("room_id", roomId).put("last_id", lastId))
            } catch (_: Exception) {
            }
        })
    }

    private fun upsertMessage(message: ChatMessage) {
        val list = messages.toMutableList()
        val index = list.indexOfFirst { it.id == message.id }
        if (index >= 0) list[index] = message else list.add(message)
        list.sortBy { it.id }
        messages = list
        adapter?.notifyDataSetChanged()
        scrollToBottom()
    }

    private fun clearReply() {
        replyId = 0L
        replyBar?.visibility = View.GONE
        replyBar?.text = ""
    }

    private fun setReply(message: ChatMessage) {
        replyId = message.id
        replyBar?.text = "Membalas #${message.id} ${message.sender}: ${message.body.take(60)} · ketuk untuk batal"
        replyBar?.visibility = View.VISIBLE
        input?.requestFocus()
    }

    private fun sendCurrent() {
        val client = api ?: return
        val roomId = currentRoomId
        if (roomId == 0L) return
        val text = input?.text?.toString()?.trim() ?: ""
        if (text.isEmpty()) {
            toast("Tulis pesan dulu")
            return
        }
        val payload = JSONObject().put("body", text)
        if (replyId != 0L) payload.put("reply_id", replyId)
        input?.setText("")
        clearReply()
        bg({
            val result = client.request("POST", "/api/rooms/$roomId/messages", payload)
            val message = result.optJSONObject("message")?.let { parseMessage(it) }
            ui {
                if (message != null && currentRoomId == roomId) upsertMessage(message)
                rooms = rooms.map { if (it.id == roomId && it.unread > 0) it.copy(unread = 0) else it }
                renderHeader()
            }
        })
    }

    private fun pickFile() {
        if (currentRoomId == 0L) return
        val intent = Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
            addCategory(Intent.CATEGORY_OPENABLE)
            type = "*/*"
        }
        try {
            startActivityForResult(intent, PICK_FILE)
        } catch (_: Exception) {
            toast("Pemilih file tidak tersedia")
        }
    }

    private fun uploadAndSend(uri: Uri) {
        val client = api ?: return
        val roomId = currentRoomId
        val text = input?.text?.toString()?.trim() ?: ""
        val localReply = replyId
        statusView?.text = "Mengunggah file..."
        bg({
            var name = "file"
            contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { cursor ->
                if (cursor.moveToFirst()) {
                    val index = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                    if (index >= 0) name = cursor.getString(index) ?: "file"
                }
            }
            val mime = contentResolver.getType(uri) ?: "application/octet-stream"
            val bytes = contentResolver.openInputStream(uri)?.use { it.readBytes() } ?: throw Exception("File tidak bisa dibaca")
            if (bytes.isEmpty()) throw Exception("File kosong")
            if (bytes.size > 10 * 1024 * 1024) throw Exception("File maksimal 10 MB")
            val uploaded = client.request("POST", "/api/files?name=${enc(name)}", raw = bytes, contentType = mime)
            val fileId = uploaded.optJSONObject("file")?.optLong("id") ?: 0L
            val payload = JSONObject().put("body", text).put("file_id", fileId)
            if (localReply != 0L) payload.put("reply_id", localReply)
            val result = client.request("POST", "/api/rooms/$roomId/messages", payload)
            val message = result.optJSONObject("message")?.let { parseMessage(it) }
            ui {
                renderHeader()
                if (currentRoomId == roomId) {
                    input?.setText("")
                    clearReply()
                    if (message != null) upsertMessage(message)
                }
            }
        }, { message ->
            renderHeader()
            toast(message)
        })
    }

    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        if (requestCode == PICK_FILE) {
            if (resultCode == RESULT_OK) data?.data?.let { uploadAndSend(it) }
            return
        }
        super.onActivityResult(requestCode, resultCode, data)
    }

    private fun showRooms() {
        val labels = rooms.map { room ->
            val unread = if (room.unread > 0) " (${room.unread})" else ""
            "${room.name}$unread"
        }.toTypedArray()
        val builder = AlertDialog.Builder(this)
            .setTitle("Ruang")
            .setItems(labels) { _, which -> rooms.getOrNull(which)?.let { switchRoom(it.id) } }
            .setNegativeButton("Tutup", null)
            .setNeutralButton("Baru") { _, _ -> showRoomCreate() }
        if (me?.isAdmin == true) {
            builder.setPositiveButton("Ubah") { _, _ -> rooms.firstOrNull { it.id == currentRoomId }?.let { showRoomEditor(it) } }
        }
        builder.show()
    }

    private fun showRoomCreate() {
        val nameField = field("Nama ruang")
        val topicField = field("Topik (opsional)")
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(20), dp(8), dp(20), 0)
        }
        box.addView(nameField)
        box.addView(topicField, margin(LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT), top = 10))
        AlertDialog.Builder(this)
            .setTitle("Ruang baru")
            .setView(box)
            .setPositiveButton("Buat") { _, _ -> createRoom(nameField.text.toString(), topicField.text.toString()) }
            .setNegativeButton("Batal", null)
            .show()
    }

    private fun createRoom(name: String, topic: String) {
        val client = api ?: return
        bg({
            client.request("POST", "/api/rooms", JSONObject().put("name", name.trim()).put("topic", topic.trim()))
            ui { refreshState() }
        })
    }

    private fun showRoomEditor(room: Room) {
        val nameField = field("Nama ruang").apply { setText(room.name) }
        val topicField = field("Topik").apply { setText(room.topic) }
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(20), dp(8), dp(20), 0)
        }
        box.addView(nameField)
        box.addView(topicField, margin(LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT), top = 10))
        AlertDialog.Builder(this)
            .setTitle("Ubah ruang")
            .setView(box)
            .setPositiveButton("Simpan") { _, _ -> patchRoom(room.id, nameField.text.toString(), topicField.text.toString()) }
            .setNeutralButton("Hapus") { _, _ -> confirmDeleteRoom(room) }
            .setNegativeButton("Batal", null)
            .show()
    }

    private fun patchRoom(id: Long, name: String, topic: String) {
        val client = api ?: return
        bg({
            client.request("PATCH", "/api/rooms/$id", JSONObject().put("name", name.trim()).put("topic", topic.trim()))
            ui { refreshState() }
        })
    }

    private fun confirmDeleteRoom(room: Room) {
        AlertDialog.Builder(this)
            .setTitle("Hapus ruang ${room.name}?")
            .setMessage("Semua pesan di ruang ini ikut terhapus.")
            .setPositiveButton("Hapus") { _, _ ->
                val client = api ?: return@setPositiveButton
                bg({
                    client.request("DELETE", "/api/rooms/${room.id}")
                    ui {
                        if (currentRoomId == room.id) {
                            currentRoomId = 0L
                            messages = emptyList()
                            adapter?.notifyDataSetChanged()
                            clearReply()
                        }
                        refreshState()
                    }
                })
            }
            .setNegativeButton("Batal", null)
            .show()
    }

    private fun showMembers() {
        val labels = members.map { member ->
            val role = if (member.isAdmin) "admin" else "member"
            val state = if (member.online) "online" else "offline"
            "${member.name} · $role · $state"
        }.toTypedArray()
        val builder = AlertDialog.Builder(this)
            .setTitle("Anggota")
            .setItems(labels, null)
            .setNegativeButton("Tutup", null)
        if (me?.isAdmin == true) {
            builder.setNeutralButton("Tambah") { _, _ -> showMemberCreate() }
            builder.setPositiveButton("Kelola") { _, _ -> showMemberPicker() }
        }
        builder.show()
    }

    private fun showMemberCreate() {
        val nameField = field("Nama anggota")
        val adminBox = CheckBox(this).apply {
            text = "Admin"
            setTextColor(TEXT)
        }
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(20), dp(8), dp(20), 0)
        }
        box.addView(nameField)
        box.addView(adminBox, margin(LinearLayout.LayoutParams(LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT), top = 6))
        AlertDialog.Builder(this)
            .setTitle("Tambah anggota")
            .setView(box)
            .setPositiveButton("Tambah") { _, _ -> createMember(nameField.text.toString().trim(), adminBox.isChecked) }
            .setNegativeButton("Batal", null)
            .show()
    }

    private fun createMember(name: String, admin: Boolean) {
        val client = api ?: return
        bg({
            val result = client.request("POST", "/api/members", JSONObject().put("name", name).put("role", if (admin) "admin" else "member"))
            val token = result.optString("token")
            ui {
                showToken("Token $name", token)
                refreshState()
            }
        })
    }

    private fun showMemberPicker() {
        val labels = members.map { it.name }.toTypedArray()
        AlertDialog.Builder(this)
            .setTitle("Kelola anggota")
            .setItems(labels) { _, which -> members.getOrNull(which)?.let { showMemberMenu(it) } }
            .setNegativeButton("Batal", null)
            .show()
    }

    private fun showMemberMenu(member: Member) {
        val options = ArrayList<Pair<String, () -> Unit>>()
        if (member.isAdmin) {
            if (members.count { it.isAdmin } > 1) options.add("Jadikan member" to { patchMemberRole(member, "member") })
        } else {
            options.add("Jadikan admin" to { patchMemberRole(member, "admin") })
        }
        options.add("Reset token" to { resetMemberToken(member) })
        AlertDialog.Builder(this)
            .setTitle(member.name)
            .setItems(options.map { it.first }.toTypedArray()) { _, which -> options[which].second() }
            .setNegativeButton("Batal", null)
            .show()
    }

    private fun patchMemberRole(member: Member, role: String) {
        val client = api ?: return
        bg({
            client.request("PATCH", "/api/members/${member.id}", JSONObject().put("role", role))
            ui { refreshState() }
        })
    }

    private fun resetMemberToken(member: Member) {
        val client = api ?: return
        bg({
            val result = client.request("POST", "/api/members/${member.id}/token")
            val token = result.optString("token")
            ui {
                showToken("Token baru ${member.name}", token)
                refreshState()
            }
        })
    }

    private fun showToken(title: String, token: String) {
        AlertDialog.Builder(this)
            .setTitle(title)
            .setMessage(token)
            .setPositiveButton("Salin") { _, _ ->
                val clipboard = getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
                clipboard.setPrimaryClip(ClipData.newPlainText(title, token))
                toast("Token disalin")
            }
            .setNegativeButton("Tutup", null)
            .show()
    }

    private fun showMessageMenu(message: ChatMessage) {
        val options = ArrayList<Pair<String, () -> Unit>>()
        options.add("Balas" to { setReply(message) })
        options.add("Reaksi" to { showReactions(message) })
        val mine = message.memberId == me?.id
        val admin = me?.isAdmin == true
        if ((mine || admin) && message.body.isNotEmpty()) options.add("Edit" to { showEdit(message) })
        if (mine || admin) options.add("Hapus" to { confirmDeleteMessage(message) })
        if (message.file != null) options.add("Buka file" to { openFile(message.file) })
        AlertDialog.Builder(this)
            .setTitle(message.sender)
            .setItems(options.map { it.first }.toTypedArray()) { _, which -> options[which].second() }
            .setNegativeButton("Tutup", null)
            .show()
    }

    private fun showReactions(message: ChatMessage) {
        AlertDialog.Builder(this)
            .setTitle("Reaksi")
            .setItems(EMOJIS) { _, which ->
                val client = api ?: return@setItems
                val emoji = EMOJIS[which]
                bg({
                    val result = client.request("POST", "/api/messages/${message.id}/reactions", JSONObject().put("emoji", emoji))
                    val updated = result.optJSONObject("message")?.let { parseMessage(it) }
                    ui { if (updated != null) upsertMessage(updated) }
                })
            }
            .setNegativeButton("Batal", null)
            .show()
    }

    private fun showEdit(message: ChatMessage) {
        val fieldView = field("Pesan").apply {
            setText(message.body)
            setSelection(text.length)
        }
        val box = LinearLayout(this).apply {
            setPadding(dp(20), dp(8), dp(20), 0)
        }
        box.addView(fieldView, LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT))
        AlertDialog.Builder(this)
            .setTitle("Edit pesan")
            .setView(box)
            .setPositiveButton("Simpan") { _, _ ->
                val client = api ?: return@setPositiveButton
                val text = fieldView.text.toString().trim()
                if (text.isEmpty()) {
                    toast("Pesan kosong")
                    return@setPositiveButton
                }
                bg({
                    val result = client.request("PATCH", "/api/messages/${message.id}", JSONObject().put("body", text))
                    val updated = result.optJSONObject("message")?.let { parseMessage(it) }
                    ui { if (updated != null) upsertMessage(updated) }
                })
            }
            .setNegativeButton("Batal", null)
            .show()
    }

    private fun confirmDeleteMessage(message: ChatMessage) {
        AlertDialog.Builder(this)
            .setTitle("Hapus pesan?")
            .setPositiveButton("Hapus") { _, _ ->
                val client = api ?: return@setPositiveButton
                bg({
                    client.request("DELETE", "/api/messages/${message.id}")
                    ui {
                        messages = messages.filter { it.id != message.id }
                        adapter?.notifyDataSetChanged()
                    }
                })
            }
            .setNegativeButton("Batal", null)
            .show()
    }

    private fun openFile(file: FileInfo) {
        val client = api ?: return
        val url = "${client.base}/api/files/${file.id}?token=${enc(client.token)}"
        try {
            startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)))
        } catch (_: Exception) {
            toast("Tidak ada aplikasi pembuka")
        }
    }

    private fun showSearch() {
        if (currentRoomId == 0L) return
        val fieldView = field("Cari pesan di ruang ini")
        val box = LinearLayout(this).apply {
            setPadding(dp(20), dp(8), dp(20), 0)
        }
        box.addView(fieldView, LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT))
        AlertDialog.Builder(this)
            .setTitle("Cari")
            .setView(box)
            .setPositiveButton("Cari") { _, _ ->
                val query = fieldView.text.toString().trim()
                if (query.isNotEmpty()) performSearch(query)
            }
            .setNegativeButton("Batal", null)
            .show()
    }

    private fun performSearch(query: String) {
        val client = api ?: return
        val roomId = currentRoomId
        bg({
            val result = client.request("GET", "/api/rooms/$roomId/messages?q=${enc(query)}&limit=50")
            val found = parseMessages(result)
            ui {
                if (found.isEmpty()) {
                    toast("Tidak ada hasil")
                    return@ui
                }
                AlertDialog.Builder(this)
                    .setTitle("Hasil")
                    .setItems(found.map { "${it.sender}: ${it.body}" }.toTypedArray()) { _, which -> showMessageMenu(found[which]) }
                    .setNegativeButton("Tutup", null)
                    .show()
            }
        })
    }

    private fun confirmChangeServer() {
        AlertDialog.Builder(this)
            .setTitle("Ganti server?")
            .setMessage("Token di perangkat ini akan dihapus.")
            .setPositiveButton("Ganti") { _, _ ->
                stopStream()
                loggedIn = false
                api = null
                me = null
                rooms = emptyList()
                members = emptyList()
                messages = emptyList()
                currentRoomId = 0L
                seq = 0L
                prefs.edit().remove("token").apply()
                showSetup()
            }
            .setNegativeButton("Batal", null)
            .show()
    }

    private fun startStream() {
        if (!loggedIn || streaming) return
        val client = api ?: return
        streaming = true
        streamThread = Thread {
            var since = seq
            while (streaming) {
                var conn: HttpURLConnection? = null
                try {
                    val target = "${client.base}/api/events?token=${enc(client.token)}&since=$since"
                    conn = URL(target).openConnection() as HttpURLConnection
                    conn.connectTimeout = 15000
                    conn.readTimeout = 0
                    streamConn = conn
                    val code = conn.responseCode
                    if (code != 200) throw Exception("Stream HTTP $code")
                    conn.inputStream.bufferedReader(Charsets.UTF_8).use { reader ->
                        while (streaming) {
                            val line = reader.readLine() ?: break
                            if (!line.startsWith("data: ")) continue
                            val event = try {
                                JSONObject(line.substring(6))
                            } catch (_: Exception) {
                                continue
                            }
                            val eventSeq = event.optLong("seq", 0L)
                            if (event.optString("type") == "reset") {
                                since = eventSeq
                            } else if (eventSeq > since) {
                                since = eventSeq
                            }
                            ui { if (streaming) handleEvent(event) }
                        }
                    }
                } catch (_: Exception) {
                    if (streaming) {
                        try {
                            Thread.sleep(1500)
                        } catch (_: InterruptedException) {
                            break
                        }
                    }
                } finally {
                    try {
                        conn?.disconnect()
                    } catch (_: Exception) {
                    }
                }
            }
        }.apply {
            isDaemon = true
            start()
        }
    }

    private fun stopStream() {
        streaming = false
        try {
            streamConn?.disconnect()
        } catch (_: Exception) {
        }
        streamThread?.interrupt()
        streamThread = null
        streamConn = null
    }

    private fun handleEvent(event: JSONObject) {
        when (event.optString("type")) {
            "hello" -> {
                val value = event.optLong("seq", 0L)
                if (value > seq) seq = value
            }
            "reset" -> {
                seq = event.optLong("seq", 0L)
                refreshState()
                if (currentRoomId != 0L) loadMessages(currentRoomId)
            }
            "message" -> {
                val message = event.optJSONObject("message")?.let { parseMessage(it) } ?: return
                if (message.roomId == currentRoomId) {
                    upsertMessage(message)
                    if (message.memberId != me?.id) markRead(currentRoomId, message.id)
                    rooms = rooms.map { if (it.id == currentRoomId && it.unread > 0) it.copy(unread = 0) else it }
                    renderHeader()
                } else {
                    refreshState()
                }
            }
            "message_delete" -> {
                val id = event.optLong("id", 0L)
                val roomId = event.optLong("room_id", 0L)
                if (roomId == currentRoomId) {
                    messages = messages.filter { it.id != id }
                    adapter?.notifyDataSetChanged()
                } else {
                    refreshState()
                }
            }
            "rooms", "members" -> refreshState()
            "presence" -> {
                val id = event.optLong("member_id", 0L)
                val online = event.optBoolean("online", false)
                val lastSeen = event.optLong("last_seen", 0L)
                members = members.map { if (it.id == id) it.copy(online = online, lastSeen = lastSeen) else it }
                renderHeader()
            }
        }
    }

    override fun onStart() {
        super.onStart()
        if (loggedIn) startStream()
    }

    override fun onStop() {
        stopStream()
        super.onStop()
    }

    override fun onBackPressed() {
        if (replyId != 0L && replyBar?.visibility == View.VISIBLE) {
            clearReply()
            return
        }
        super.onBackPressed()
    }

    override fun onDestroy() {
        stopStream()
        executor.shutdownNow()
        super.onDestroy()
    }

    private inner class MessageAdapter : BaseAdapter() {
        override fun getCount(): Int = messages.size
        override fun getItem(position: Int): Any = messages[position]
        override fun getItemId(position: Int): Long = messages[position].id
        override fun getView(position: Int, convertView: View?, parent: ViewGroup?): View {
            val message = messages[position]
            val box = LinearLayout(this@MainActivity).apply {
                orientation = LinearLayout.VERTICAL
                setPadding(dp(4), dp(10), dp(4), dp(10))
            }
            val head = LinearLayout(this@MainActivity).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
            }
            val mine = message.memberId == me?.id
            head.addView(tv(message.sender + if (mine) " (kamu)" else "", 13f, TEXT, true))
            val stamp = formatTime(message.createdAt) + if (message.editedAt != 0L) " · diedit" else ""
            head.addView(tv(stamp, 10f, MUTED), margin(LinearLayout.LayoutParams(LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT), start = 8))
            box.addView(head)
            if (message.replyId != 0L) {
                box.addView(tv("↳ balasan #${message.replyId}", 11f, MUTED))
            }
            if (message.body.isNotEmpty()) {
                box.addView(tv(message.body, 15f, TEXT).apply { setPadding(0, dp(3), 0, 0) })
            }
            message.file?.let { file ->
                box.addView(tv("📎 ${file.name}", 12f, TEXT).apply { setPadding(0, dp(4), 0, 0) })
            }
            if (message.reactions.isNotEmpty()) {
                val summary = message.reactions.map { (emoji, ids) -> if (ids.size > 1) "$emoji ${ids.size}" else emoji }.joinToString("  ")
                box.addView(tv(summary, 12f, TEXT).apply { setPadding(0, dp(4), 0, 0) })
            }
            return box
        }
    }

    private fun formatTime(ms: Long): String {
        if (ms <= 0L) return ""
        val pattern = if (System.currentTimeMillis() - ms > 86400000L) "dd/MM HH:mm" else "HH:mm"
        return SimpleDateFormat(pattern, Locale.getDefault()).format(Date(ms))
    }

    companion object {
        private const val PICK_FILE = 1001
    }
}
