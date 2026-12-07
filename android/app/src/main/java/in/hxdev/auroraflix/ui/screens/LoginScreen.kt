package `in`.hxdev.auroraflix.ui.screens

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Badge
import androidx.compose.material.icons.rounded.Lock
import androidx.compose.material.icons.rounded.Person
import androidx.compose.material.icons.rounded.PlayArrow
import androidx.compose.material.icons.rounded.Visibility
import androidx.compose.material.icons.rounded.VisibilityOff
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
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
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import `in`.hxdev.auroraflix.data.remote.AuroraApiClient
import `in`.hxdev.auroraflix.ui.components.AuroraGlossyButton
import `in`.hxdev.auroraflix.ui.theme.GoldBorder
import `in`.hxdev.auroraflix.ui.theme.GoldBorderStrong
import `in`.hxdev.auroraflix.ui.theme.GoldBright
import `in`.hxdev.auroraflix.ui.theme.GoldInk
import `in`.hxdev.auroraflix.ui.theme.GoldPrimary
import `in`.hxdev.auroraflix.ui.theme.ObsidianBg
import `in`.hxdev.auroraflix.ui.theme.ObsidianCard
import `in`.hxdev.auroraflix.ui.theme.ObsidianElevated
import `in`.hxdev.auroraflix.ui.theme.StatusDanger
import `in`.hxdev.auroraflix.ui.theme.TextPrimary
import `in`.hxdev.auroraflix.ui.theme.TextSecondary
import kotlinx.coroutines.launch

@Composable
fun LoginScreen(
    apiClient: AuroraApiClient,
    onLoginSuccess: () -> Unit,
) {
    val scope = rememberCoroutineScope()
    var isRegisterMode by remember { mutableStateOf(false) }
    var displayName by remember { mutableStateOf("") }
    var username by remember { mutableStateOf("") }
    var password by remember { mutableStateOf("") }
    var confirmPassword by remember { mutableStateOf("") }
    var showPassword by remember { mutableStateOf(false) }
    var loading by remember { mutableStateOf(false) }
    var errorMsg by remember { mutableStateOf<String?>(null) }

    fun submit() {
        if (loading) return
        if (isRegisterMode && password != confirmPassword) {
            errorMsg = "Passwords do not match"
            return
        }
        loading = true
        errorMsg = null
        scope.launch {
            val res = if (isRegisterMode) {
                apiClient.register(username, displayName, password)
            } else {
                apiClient.login(username, password)
            }
            loading = false
            res.onSuccess {
                onLoginSuccess()
            }.onFailure { err ->
                errorMsg = err.message ?: "Authentication failed"
            }
        }
    }

    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(
                Brush.radialGradient(
                    colors = listOf(GoldPrimary.copy(alpha = 0.22f), ObsidianBg),
                    radius = 1100f,
                )
            )
            .imePadding()
            .padding(20.dp),
        contentAlignment = Alignment.Center,
    ) {
        Column(
            modifier = Modifier
                .widthIn(max = 430.dp)
                .fillMaxWidth()
                .clip(RoundedCornerShape(24.dp))
                .background(ObsidianCard.copy(alpha = 0.95f))
                .border(1.dp, GoldBorderStrong, RoundedCornerShape(24.dp))
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 24.dp, vertical = 28.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Box(
                modifier = Modifier
                    .size(62.dp)
                    .clip(CircleShape)
                    .background(Brush.linearGradient(listOf(GoldBright, GoldPrimary)))
                    .padding(4.dp),
                contentAlignment = Alignment.Center,
            ) {
                Icon(
                    imageVector = Icons.Rounded.PlayArrow,
                    contentDescription = null,
                    tint = GoldInk,
                    modifier = Modifier.size(36.dp),
                )
            }
            Spacer(Modifier.height(14.dp))
            Text(
                text = "AURORAFLIX",
                style = MaterialTheme.typography.headlineSmall.copy(
                    letterSpacing = 3.2.sp,
                    fontWeight = FontWeight.Black,
                    color = GoldBright,
                ),
            )
            Spacer(Modifier.height(4.dp))
            Text(
                text = if (isRegisterMode) "Create your viewer account" else "Sign in to start watching",
                style = MaterialTheme.typography.bodyMedium,
                color = TextSecondary,
            )
            Spacer(Modifier.height(20.dp))

            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(RoundedCornerShape(14.dp))
                    .background(ObsidianElevated)
                    .border(1.dp, GoldBorder, RoundedCornerShape(14.dp))
                    .padding(4.dp),
            ) {
                AuthTabButton(
                    label = "Sign In",
                    selected = !isRegisterMode,
                    modifier = Modifier.weight(1f),
                    onClick = {
                        isRegisterMode = false
                        errorMsg = null
                    },
                )
                AuthTabButton(
                    label = "Register",
                    selected = isRegisterMode,
                    modifier = Modifier.weight(1f),
                    onClick = {
                        isRegisterMode = true
                        errorMsg = null
                    },
                )
            }

            Spacer(Modifier.height(20.dp))

            val fieldColors = OutlinedTextFieldDefaults.colors(
                focusedBorderColor = GoldBright,
                unfocusedBorderColor = GoldBorder,
                focusedContainerColor = ObsidianElevated,
                unfocusedContainerColor = ObsidianElevated,
                focusedTextColor = TextPrimary,
                unfocusedTextColor = TextPrimary,
                focusedLabelColor = GoldBright,
                unfocusedLabelColor = TextSecondary,
                cursorColor = GoldBright,
            )

            if (isRegisterMode) {
                OutlinedTextField(
                    value = displayName,
                    onValueChange = { displayName = it },
                    label = { Text("Name") },
                    placeholder = { Text("Your display name") },
                    leadingIcon = { Icon(Icons.Rounded.Badge, null, tint = GoldPrimary) },
                    singleLine = true,
                    colors = fieldColors,
                    shape = RoundedCornerShape(14.dp),
                    keyboardOptions = KeyboardOptions(imeAction = ImeAction.Next),
                    modifier = Modifier.fillMaxWidth(),
                )
                Spacer(Modifier.height(12.dp))
            }

            OutlinedTextField(
                value = username,
                onValueChange = { username = it },
                label = { Text("Username") },
                placeholder = { Text(if (isRegisterMode) "Choose a username (3+ chars)" else "Enter your username") },
                leadingIcon = { Icon(Icons.Rounded.Person, null, tint = GoldPrimary) },
                singleLine = true,
                colors = fieldColors,
                shape = RoundedCornerShape(14.dp),
                keyboardOptions = KeyboardOptions(
                    keyboardType = KeyboardType.Text,
                    imeAction = ImeAction.Next,
                ),
                modifier = Modifier.fillMaxWidth(),
            )
            Spacer(Modifier.height(12.dp))

            OutlinedTextField(
                value = password,
                onValueChange = { password = it },
                label = { Text("Password") },
                placeholder = { Text(if (isRegisterMode) "Create password (min 4 chars)" else "Enter your password") },
                leadingIcon = { Icon(Icons.Rounded.Lock, null, tint = GoldPrimary) },
                trailingIcon = {
                    IconButton(onClick = { showPassword = !showPassword }) {
                        Icon(
                            imageVector = if (showPassword) Icons.Rounded.VisibilityOff else Icons.Rounded.Visibility,
                            contentDescription = "Toggle password",
                            tint = TextSecondary,
                        )
                    }
                },
                visualTransformation = if (showPassword) VisualTransformation.None else PasswordVisualTransformation(),
                singleLine = true,
                colors = fieldColors,
                shape = RoundedCornerShape(14.dp),
                keyboardOptions = KeyboardOptions(
                    keyboardType = KeyboardType.Password,
                    imeAction = if (isRegisterMode) ImeAction.Next else ImeAction.Done,
                ),
                keyboardActions = KeyboardActions(onDone = { if (!isRegisterMode) submit() }),
                modifier = Modifier.fillMaxWidth(),
            )

            if (isRegisterMode) {
                Spacer(Modifier.height(12.dp))
                OutlinedTextField(
                    value = confirmPassword,
                    onValueChange = { confirmPassword = it },
                    label = { Text("Confirm Password") },
                    placeholder = { Text("Re-enter password") },
                    leadingIcon = { Icon(Icons.Rounded.Lock, null, tint = GoldPrimary) },
                    visualTransformation = if (showPassword) VisualTransformation.None else PasswordVisualTransformation(),
                    singleLine = true,
                    colors = fieldColors,
                    shape = RoundedCornerShape(14.dp),
                    keyboardOptions = KeyboardOptions(
                        keyboardType = KeyboardType.Password,
                        imeAction = ImeAction.Done,
                    ),
                    keyboardActions = KeyboardActions(onDone = { submit() }),
                    modifier = Modifier.fillMaxWidth(),
                )
            }

            if (!errorMsg.isNullOrBlank()) {
                Spacer(Modifier.height(14.dp))
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(10.dp))
                        .background(StatusDanger.copy(alpha = 0.14f))
                        .border(1.dp, StatusDanger.copy(alpha = 0.5f), RoundedCornerShape(10.dp))
                        .padding(11.dp),
                ) {
                    Text(
                        text = errorMsg.orEmpty(),
                        color = Color(0xFFFCA5A5),
                        fontSize = 13.sp,
                    )
                }
            }

            Spacer(Modifier.height(22.dp))
            AuroraGlossyButton(
                onClick = { submit() },
                enabled = !loading,
                height = 52.dp,
                shape = RoundedCornerShape(14.dp),
                modifier = Modifier.fillMaxWidth(),
            ) {
                if (loading) {
                    CircularProgressIndicator(
                        color = GoldInk,
                        strokeWidth = 2.5.dp,
                        modifier = Modifier.size(22.dp),
                    )
                } else {
                    Text(
                        text = if (isRegisterMode) "Create Account" else "Sign In",
                        fontWeight = FontWeight.ExtraBold,
                        fontSize = 15.sp,
                    )
                }
            }

            Spacer(Modifier.height(16.dp))
            Text(
                text = if (isRegisterMode) {
                    "Already have an account? Sign In"
                } else {
                    "New to AuroraFlix? Create an account"
                },
                color = GoldBright,
                fontSize = 13.sp,
                fontWeight = FontWeight.SemiBold,
                textAlign = TextAlign.Center,
                modifier = Modifier
                    .clip(RoundedCornerShape(8.dp))
                    .clickable {
                        isRegisterMode = !isRegisterMode
                        errorMsg = null
                    }
                    .padding(horizontal = 10.dp, vertical = 6.dp),
            )
        }
    }
}

@Composable
private fun AuthTabButton(
    label: String,
    selected: Boolean,
    modifier: Modifier = Modifier,
    onClick: () -> Unit,
) {
    Box(
        modifier = modifier
            .clip(RoundedCornerShape(10.dp))
            .background(if (selected) GoldPrimary else Color.Transparent)
            .clickable(onClick = onClick)
            .padding(vertical = 10.dp),
        contentAlignment = Alignment.Center,
    ) {
        Text(
            text = label,
            color = if (selected) GoldInk else TextSecondary,
            fontWeight = if (selected) FontWeight.ExtraBold else FontWeight.SemiBold,
            fontSize = 13.sp,
        )
    }
}
