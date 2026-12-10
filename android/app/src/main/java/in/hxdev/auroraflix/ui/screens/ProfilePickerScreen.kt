package `in`.hxdev.auroraflix.ui.screens

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Add
import androidx.compose.material.icons.rounded.Delete
import androidx.compose.material.icons.rounded.Edit
import androidx.compose.material.icons.rounded.Lock
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import `in`.hxdev.auroraflix.data.local.UserPreferences
import `in`.hxdev.auroraflix.data.model.UserProfileDto
import `in`.hxdev.auroraflix.data.remote.AuroraApiClient
import `in`.hxdev.auroraflix.ui.components.AuroraPlayWordmark
import `in`.hxdev.auroraflix.ui.components.AuroraVaultMiniCrest
import `in`.hxdev.auroraflix.ui.components.PROFILE_AVATAR_IDS
import `in`.hxdev.auroraflix.ui.components.ProfileAvatarBadge
import `in`.hxdev.auroraflix.ui.theme.GoldBorder
import `in`.hxdev.auroraflix.ui.theme.GoldBright
import `in`.hxdev.auroraflix.ui.theme.GoldInk
import `in`.hxdev.auroraflix.ui.theme.GoldPrimary
import `in`.hxdev.auroraflix.ui.theme.ObsidianBg
import `in`.hxdev.auroraflix.ui.theme.ObsidianCard
import `in`.hxdev.auroraflix.ui.theme.StatusDanger
import `in`.hxdev.auroraflix.ui.theme.StatusEmerald
import `in`.hxdev.auroraflix.ui.theme.TextPrimary
import `in`.hxdev.auroraflix.ui.theme.TextSecondary
import kotlinx.coroutines.launch

@Composable
fun ProfilePickerScreen(
    apiClient: AuroraApiClient,
    userPreferences: UserPreferences,
    onProfileSelected: () -> Unit,
) {
    val scope = rememberCoroutineScope()
    val snackbar = remember { SnackbarHostState() }
    var profiles by remember { mutableStateOf<List<UserProfileDto>>(emptyList()) }
    var loading by remember { mutableStateOf(true) }
    var editMode by remember { mutableStateOf(false) }

    var pinTarget by remember { mutableStateOf<UserProfileDto?>(null) }
    var editorTarget by remember { mutableStateOf<UserProfileDto?>(null) }
    var showCreateDialog by remember { mutableStateOf(false) }

    fun loadProfiles() {
        scope.launch {
            loading = profiles.isEmpty()
            apiClient.getProfiles()
                .onSuccess { resp -> profiles = resp.profiles }
                .onFailure { snackbar.showSnackbar(it.message ?: "Failed to load profiles") }
            loading = false
        }
    }

    LaunchedEffect(Unit) { loadProfiles() }

    Scaffold(
        containerColor = ObsidianBg,
        snackbarHost = { SnackbarHost(snackbar) },
    ) { inner ->
        Box(
            modifier = Modifier
                .fillMaxSize()
                .background(
                    Brush.radialGradient(
                        listOf(Color(0x28D4AF37), ObsidianBg),
                        radius = 1200f,
                    )
                )
                .statusBarsPadding()
                .padding(inner)
                .padding(horizontal = 20.dp, vertical = 16.dp),
        ) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .align(Alignment.TopCenter),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    AuroraVaultMiniCrest(size = 24.dp)
                    Spacer(Modifier.width(8.dp))
                    AuroraPlayWordmark(fontSize = 18.sp)
                }
                TextButton(onClick = { editMode = !editMode }) {
                    Icon(Icons.Rounded.Edit, null, tint = GoldBright, modifier = Modifier.size(16.dp))
                    Spacer(Modifier.width(4.dp))
                    Text(if (editMode) "Done" else "Edit", color = GoldBright, fontWeight = FontWeight.SemiBold)
                }
            }

            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .align(Alignment.Center),
                horizontalAlignment = Alignment.CenterHorizontally,
            ) {
                Text(
                    text = if (editMode) "Manage Profiles" else "Who's Watching?",
                    style = MaterialTheme.typography.headlineMedium,
                    color = TextPrimary,
                    fontWeight = FontWeight.Bold,
                )
                Spacer(Modifier.height(6.dp))
                Text(
                    text = if (editMode) "Tap any profile to customize avatar, Kids mode, or PIN" else "Choose your personal watchlist & continue watching space",
                    color = TextSecondary,
                    fontSize = 13.sp,
                    textAlign = TextAlign.Center,
                )
                Spacer(Modifier.height(26.dp))

                if (loading) {
                    CircularProgressIndicator(color = GoldBright)
                } else {
                    val activeId = userPreferences.current.activeProfileId
                    LazyVerticalGrid(
                        columns = GridCells.Fixed(2),
                        contentPadding = PaddingValues(8.dp),
                        horizontalArrangement = Arrangement.spacedBy(16.dp),
                        verticalArrangement = Arrangement.spacedBy(16.dp),
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        items(profiles, key = { it.id }) { prof ->
                            Column(
                                modifier = Modifier
                                    .clip(RoundedCornerShape(16.dp))
                                    .background(ObsidianCard)
                                    .border(
                                        width = if (prof.id == activeId) 1.8.dp else 1.dp,
                                        color = if (prof.id == activeId) GoldBright else GoldBorder,
                                        shape = RoundedCornerShape(16.dp),
                                    )
                                    .clickable {
                                        if (editMode) {
                                            editorTarget = prof
                                        } else if (prof.hasPin) {
                                            pinTarget = prof
                                        } else {
                                            userPreferences.setActiveProfile(prof.id, prof.name, prof.avatarId, prof.isKids)
                                            onProfileSelected()
                                        }
                                    }
                                    .padding(16.dp),
                                horizontalAlignment = Alignment.CenterHorizontally,
                            ) {
                                Box(contentAlignment = Alignment.Center) {
                                    ProfileAvatarBadge(
                                        avatarId = prof.avatarId,
                                        isKids = prof.isKids,
                                        size = 76.dp,
                                        highlighted = prof.id == activeId,
                                    )
                                    if (editMode) {
                                        Box(
                                            modifier = Modifier
                                                .matchParentSize()
                                                .clip(RoundedCornerShape(16.dp))
                                                .background(Color(0x88000000)),
                                            contentAlignment = Alignment.Center,
                                        ) {
                                            Icon(Icons.Rounded.Edit, null, tint = GoldBright, modifier = Modifier.size(28.dp))
                                        }
                                    }
                                    if (prof.hasPin && !editMode) {
                                        Box(
                                            modifier = Modifier
                                                .align(Alignment.BottomEnd)
                                                .padding(4.dp)
                                                .size(22.dp)
                                                .clip(CircleShape)
                                                .background(ObsidianBg)
                                                .border(1.dp, GoldBorder, CircleShape),
                                            contentAlignment = Alignment.Center,
                                        ) {
                                            Icon(Icons.Rounded.Lock, null, tint = GoldBright, modifier = Modifier.size(12.dp))
                                        }
                                    }
                                }
                                Spacer(Modifier.height(10.dp))
                                Text(prof.name, color = TextPrimary, fontWeight = FontWeight.Bold, fontSize = 15.sp, maxLines = 1)
                                if (prof.isKids) {
                                    Spacer(Modifier.height(2.dp))
                                    Text("KIDS SAFE", color = StatusEmerald, fontSize = 10.sp, fontWeight = FontWeight.ExtraBold)
                                }
                            }
                        }

                        if (profiles.size < 5) {
                            item(key = "add_profile") {
                                Column(
                                    modifier = Modifier
                                        .clip(RoundedCornerShape(16.dp))
                                        .background(Color(0x6614141B))
                                        .border(1.dp, GoldBorder, RoundedCornerShape(16.dp))
                                        .clickable { showCreateDialog = true }
                                        .padding(16.dp),
                                    horizontalAlignment = Alignment.CenterHorizontally,
                                    verticalArrangement = Arrangement.Center,
                                ) {
                                    Box(
                                        modifier = Modifier
                                            .size(76.dp)
                                            .clip(RoundedCornerShape(16.dp))
                                            .background(Color(0x22D4AF37)),
                                        contentAlignment = Alignment.Center,
                                    ) {
                                        Icon(Icons.Rounded.Add, contentDescription = "Add Profile", tint = GoldBright, modifier = Modifier.size(34.dp))
                                    }
                                    Spacer(Modifier.height(10.dp))
                                    Text("Add Profile", color = GoldBright, fontWeight = FontWeight.SemiBold, fontSize = 14.sp)
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    pinTarget?.let { target ->
        ProfilePinDialog(
            profile = target,
            apiClient = apiClient,
            onDismiss = { pinTarget = null },
            onVerified = {
                pinTarget = null
                userPreferences.setActiveProfile(target.id, target.name, target.avatarId, target.isKids)
                onProfileSelected()
            },
        )
    }

    if (showCreateDialog || editorTarget != null) {
        ProfileEditorDialog(
            existing = editorTarget,
            apiClient = apiClient,
            onDismiss = {
                showCreateDialog = false
                editorTarget = null
            },
            onSaved = {
                showCreateDialog = false
                editorTarget = null
                loadProfiles()
            },
        )
    }
}

@Composable
private fun ProfilePinDialog(
    profile: UserProfileDto,
    apiClient: AuroraApiClient,
    onDismiss: () -> Unit,
    onVerified: () -> Unit,
) {
    val scope = rememberCoroutineScope()
    var pin by remember { mutableStateOf("") }
    var checking by remember { mutableStateOf(false) }
    var err by remember { mutableStateOf<String?>(null) }

    AlertDialog(
        onDismissRequest = onDismiss,
        containerColor = ObsidianCard,
        title = { Text("Enter PIN for ${profile.name}", color = GoldBright, fontWeight = FontWeight.Bold) },
        text = {
            Column {
                OutlinedTextField(
                    value = pin,
                    onValueChange = { next -> if (next.length <= 4 && next.all { it.isDigit() }) pin = next },
                    label = { Text("4-Digit PIN") },
                    singleLine = true,
                    visualTransformation = PasswordVisualTransformation(),
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.NumberPassword),
                    colors = OutlinedTextFieldDefaults.colors(
                        focusedBorderColor = GoldBright,
                        unfocusedBorderColor = GoldBorder,
                        focusedTextColor = TextPrimary,
                        unfocusedTextColor = TextPrimary,
                    ),
                )
                if (err != null) {
                    Spacer(Modifier.height(8.dp))
                    Text(err.orEmpty(), color = StatusDanger, fontSize = 12.sp)
                }
            }
        },
        confirmButton = {
            Button(
                enabled = pin.length == 4 && !checking,
                onClick = {
                    checking = true
                    err = null
                    scope.launch {
                        apiClient.verifyProfilePin(profile.id, pin)
                            .onSuccess { ok ->
                                checking = false
                                if (ok) onVerified() else err = "Incorrect PIN"
                            }
                            .onFailure {
                                checking = false
                                err = it.message ?: "Incorrect PIN"
                            }
                    }
                },
                colors = ButtonDefaults.buttonColors(containerColor = GoldPrimary, contentColor = GoldInk),
            ) {
                Text(if (checking) "Checking..." else "Unlock", fontWeight = FontWeight.Bold)
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) { Text("Cancel", color = TextSecondary) }
        },
    )
}

@Composable
private fun ProfileEditorDialog(
    existing: UserProfileDto?,
    apiClient: AuroraApiClient,
    onDismiss: () -> Unit,
    onSaved: () -> Unit,
) {
    val scope = rememberCoroutineScope()
    var name by remember { mutableStateOf(existing?.name ?: "") }
    var avatarId by remember { mutableStateOf(existing?.avatarId ?: PROFILE_AVATAR_IDS.first()) }
    var pin by remember { mutableStateOf("") }
    var clearPin by remember { mutableStateOf(false) }
    var isKids by remember { mutableStateOf(existing?.isKids ?: false) }
    var saving by remember { mutableStateOf(false) }
    var errorMsg by remember { mutableStateOf<String?>(null) }

    AlertDialog(
        onDismissRequest = onDismiss,
        containerColor = ObsidianCard,
        title = {
            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                Text(if (existing == null) "Create Profile" else "Edit Profile", color = GoldBright, fontWeight = FontWeight.Bold)
                if (existing != null && !existing.isDefault) {
                    IconButton(onClick = {
                        saving = true
                        scope.launch {
                            apiClient.deleteProfile(existing.id)
                                .onSuccess { onSaved() }
                                .onFailure { errorMsg = it.message; saving = false }
                        }
                    }) {
                        Icon(Icons.Rounded.Delete, contentDescription = "Delete", tint = StatusDanger)
                    }
                }
            }
        },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                OutlinedTextField(
                    value = name,
                    onValueChange = { if (it.length <= 24) name = it },
                    label = { Text("Profile Name") },
                    singleLine = true,
                    colors = OutlinedTextFieldDefaults.colors(
                        focusedBorderColor = GoldBright,
                        unfocusedBorderColor = GoldBorder,
                        focusedTextColor = TextPrimary,
                        unfocusedTextColor = TextPrimary,
                    ),
                    modifier = Modifier.fillMaxWidth(),
                )
                Text("Avatar Style", color = TextSecondary, fontSize = 12.sp)
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    PROFILE_AVATAR_IDS.take(5).forEach { id ->
                        Box(modifier = Modifier.clickable { avatarId = id }) {
                            ProfileAvatarBadge(avatarId = id, size = 44.dp, highlighted = avatarId == id)
                        }
                    }
                }
                OutlinedTextField(
                    value = pin,
                    onValueChange = { next ->
                        if (next.length <= 4 && next.all { it.isDigit() }) {
                            pin = next
                            clearPin = false
                        }
                    },
                    label = { Text(if (existing?.hasPin == true) "New 4-Digit PIN (blank = keep)" else "Optional 4-Digit PIN Lock") },
                    singleLine = true,
                    visualTransformation = PasswordVisualTransformation(),
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.NumberPassword),
                    colors = OutlinedTextFieldDefaults.colors(
                        focusedBorderColor = GoldBright,
                        unfocusedBorderColor = GoldBorder,
                        focusedTextColor = TextPrimary,
                        unfocusedTextColor = TextPrimary,
                    ),
                    modifier = Modifier.fillMaxWidth(),
                )
                if (existing?.hasPin == true) {
                    OutlinedButton(
                        onClick = { clearPin = true; pin = "" },
                        border = BorderStroke(1.dp, GoldBorder),
                    ) {
                        Text(if (clearPin) "PIN will be cleared on Save" else "Remove Profile PIN", color = GoldBright, fontSize = 12.sp)
                    }
                }
                if (existing == null || !existing.isDefault) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            Text("Kids Mode", color = TextPrimary, fontWeight = FontWeight.SemiBold)
                            Text("Filters catalog to family & animation", color = TextSecondary, fontSize = 11.sp)
                        }
                        Switch(
                            checked = isKids,
                            onCheckedChange = { isKids = it },
                            colors = SwitchDefaults.colors(checkedThumbColor = GoldInk, checkedTrackColor = GoldPrimary),
                        )
                    }
                }
                if (errorMsg != null) {
                    Text(errorMsg.orEmpty(), color = StatusDanger, fontSize = 12.sp)
                }
            }
        },
        confirmButton = {
            Button(
                enabled = name.trim().isNotEmpty() && !saving && (pin.isEmpty() || pin.length == 4),
                onClick = {
                    saving = true
                    errorMsg = null
                    scope.launch {
                        val res = if (existing == null) {
                            apiClient.createProfile(name.trim(), avatarId, pin, isKids)
                        } else {
                            apiClient.updateProfile(
                                id = existing.id,
                                name = name.trim(),
                                avatarId = avatarId,
                                pin = pin.ifBlank { null },
                                clearPin = clearPin,
                                isKids = if (existing.isDefault) null else isKids,
                            )
                        }
                        saving = false
                        res.onSuccess { onSaved() }
                            .onFailure { errorMsg = it.message ?: "Save failed" }
                    }
                },
                colors = ButtonDefaults.buttonColors(containerColor = GoldPrimary, contentColor = GoldInk),
            ) {
                Text(if (saving) "Saving..." else "Save", fontWeight = FontWeight.Bold)
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) { Text("Cancel", color = TextSecondary) }
        },
    )
}
