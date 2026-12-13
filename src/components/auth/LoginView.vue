<script setup>
import { onMounted, ref } from "vue";
import { useAuthStore } from "@/stores";
import { oidcLoginUrl } from "@/lib/api.js";

const auth = useAuthStore();

const username = ref("");
const password = ref("");
const showPassword = ref(false);
const error = ref("");
const usernameInput = ref(null);

// Keycloak/OpenID Connect sign-in is a full-page redirect to the server,
// which then bounces to the provider.
const ssoHref = oidcLoginUrl();
const ssoError = ref("");

// The server sends the browser back with a short sso_error code; turn it
// into a sentence and clean the URL.
const SSO_ERRORS = {
  provider_unreachable:
    "The identity provider could not be reached. Check that Keycloak is running, then try again.",
  provider_error: "The identity provider reported an error. Try again.",
  invalid_state:
    "The sign-in request expired. Start again from the sign-in button.",
  exchange_failed:
    "The identity provider did not complete the sign-in. Try again.",
  missing_id_token:
    "The identity provider returned no identity token. Check the client configuration.",
  invalid_token:
    "The identity token could not be verified. Check the client and realm configuration.",
  not_allowed: "Your account is not in a group allowed to use this dashboard.",
  missing_claim:
    "Your account has no username claim this dashboard can use. Check the client's claim mapping.",
  internal_error: "Sign-in failed on the server. Check the server log.",
};

onMounted(() => {
  const params = new URLSearchParams(window.location.search);
  const code = params.get("sso_error");
  if (!code) return;
  ssoError.value = SSO_ERRORS[code] || "Single sign-on failed. Try again.";
  params.delete("sso_error");
  const query = params.toString();
  window.history.replaceState(
    {},
    "",
    window.location.pathname + (query ? `?${query}` : ""),
  );
});

async function submit() {
  error.value = "";
  if (!username.value || !password.value) {
    error.value = "Enter your username and password.";
    return;
  }
  try {
    await auth.signIn(username.value, password.value);
  } catch (err) {
    const status = err?.response?.status;
    if (status === 401) {
      error.value = "Invalid username or password.";
      password.value = "";
    } else if (status === 403) {
      error.value = "Local sign-in is disabled. Use single sign-on.";
    } else if (status === 429) {
      error.value = "Too many attempts. Wait a few minutes and try again.";
    } else {
      error.value = "Could not sign in. Check the server and try again.";
    }
    usernameInput.value?.focus();
  }
}

function focusPassword(event) {
  if (event.key === "Enter") {
    document.getElementById("login-password")?.focus();
  }
}
</script>

<template>
  <div class="login-page">
    <div class="login-glow" aria-hidden="true"></div>

    <main class="login-card" role="main">
      <div class="brand">
        <span class="brand-mark" aria-hidden="true">
          <svg
            width="26"
            height="26"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="2"
            stroke-linecap="round"
            stroke-linejoin="round"
          >
            <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
          </svg>
        </span>
        <h1 class="brand-title">Parse DMARC</h1>
      </div>

      <p class="login-subtitle">Sign in to view your DMARC reports.</p>

      <p v-if="ssoError || error" class="login-error" role="alert">
        {{ ssoError || error }}
      </p>

      <!-- Single sign-on (Keycloak) -->
      <div v-if="auth.ssoEnabled" class="sso-section">
        <a class="login-submit sso-submit" :href="ssoHref">
          <svg
            width="18"
            height="18"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="2"
            stroke-linecap="round"
            stroke-linejoin="round"
            aria-hidden="true"
          >
            <rect x="3" y="11" width="18" height="11" rx="2" ry="2" />
            <path d="M7 11V7a5 5 0 0 1 10 0v4" />
          </svg>
          {{ auth.ssoLabel || "Sign in with SSO" }}
        </a>
        <p class="sso-hint">
          You will be redirected to your organization's sign-in page.
        </p>
      </div>

      <div
        v-if="auth.ssoEnabled && auth.localLoginEnabled"
        class="login-divider"
        role="separator"
      >
        <span>or sign in with a local account</span>
      </div>

      <form
        v-if="auth.localLoginEnabled"
        class="login-form"
        novalidate
        @submit.prevent="submit"
      >
        <div class="field">
          <label for="login-username">Username</label>
          <input
            id="login-username"
            ref="usernameInput"
            v-model="username"
            type="text"
            name="username"
            autocomplete="username"
            autocapitalize="none"
            spellcheck="false"
            :aria-invalid="Boolean(error)"
            :autofocus="!auth.ssoEnabled"
            @keydown="focusPassword"
          />
        </div>

        <div class="field">
          <label for="login-password">Password</label>
          <div class="password-wrap">
            <input
              id="login-password"
              v-model="password"
              :type="showPassword ? 'text' : 'password'"
              name="password"
              autocomplete="current-password"
              :aria-invalid="Boolean(error)"
            />
            <button
              type="button"
              class="password-toggle"
              :aria-label="showPassword ? 'Hide password' : 'Show password'"
              :title="showPassword ? 'Hide password' : 'Show password'"
              @click="showPassword = !showPassword"
            >
              <svg
                v-if="!showPassword"
                width="18"
                height="18"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="2"
                stroke-linecap="round"
                stroke-linejoin="round"
              >
                <path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7-10-7-10-7z" />
                <circle cx="12" cy="12" r="3" />
              </svg>
              <svg
                v-else
                width="18"
                height="18"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="2"
                stroke-linecap="round"
                stroke-linejoin="round"
              >
                <path
                  d="M17.94 17.94A10.94 10.94 0 0 1 12 19c-6.5 0-10-7-10-7a20 20 0 0 1 5.06-5.94"
                />
                <path
                  d="M9.9 4.24A10.94 10.94 0 0 1 12 4c6.5 0 10 7 10 7a20 20 0 0 1-3.22 4.19"
                />
                <line x1="2" y1="2" x2="22" y2="22" />
              </svg>
            </button>
          </div>
        </div>

        <button
          class="login-submit"
          :class="{ secondary: auth.ssoEnabled }"
          type="submit"
          :disabled="auth.signingIn"
        >
          <span v-if="auth.signingIn" class="spinner" aria-hidden="true"></span>
          {{ auth.signingIn ? "Signing in…" : "Sign in" }}
        </button>
      </form>

      <p class="login-footer">
        <template v-if="auth.ssoEnabled">
          Accounts are managed by your identity provider. Reports stay on this
          server.
        </template>
        <template v-else>
          Your reports stay on this server. Credentials are checked here, never
          sent anywhere else.
        </template>
      </p>
    </main>
  </div>
</template>

<style scoped>
.login-page {
  position: relative;
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
  background: var(--bg-app);
  overflow: hidden;
}

.login-glow {
  position: absolute;
  inset: -20% -10% auto -10%;
  height: 70vh;
  background: radial-gradient(
    60% 60% at 50% 20%,
    var(--c-primary-soft, rgba(99, 102, 241, 0.18)),
    transparent 70%
  );
  pointer-events: none;
}

.login-card {
  position: relative;
  width: 100%;
  max-width: 400px;
  background: var(--bg-card);
  border: 1px solid var(--border-subtle);
  border-radius: 14px;
  padding: 32px;
  box-shadow: 0 20px 60px rgba(15, 23, 42, 0.12);
}

.brand {
  display: flex;
  align-items: center;
  gap: 12px;
}

.brand-mark {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 44px;
  height: 44px;
  border-radius: 10px;
  background: var(--c-primary);
  color: #fff;
  flex-shrink: 0;
}

.brand-title {
  margin: 0;
  font-size: 1.375rem;
  font-weight: 700;
  color: var(--text-main);
  letter-spacing: -0.01em;
}

.login-subtitle {
  margin: 14px 0 24px;
  font-size: 0.875rem;
  color: var(--text-muted);
}

.login-form {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.field label {
  font-size: 0.8125rem;
  font-weight: 600;
  color: var(--text-main);
}

.field input {
  width: 100%;
  box-sizing: border-box;
  padding: 10px 12px;
  border: 1px solid var(--border-subtle);
  border-radius: 8px;
  background: var(--bg-app);
  color: var(--text-main);
  font-size: 0.9375rem;
  font-family: var(--font-sans);
  transition:
    border-color 0.15s,
    box-shadow 0.15s;
}

.field input:focus {
  outline: none;
  border-color: var(--c-primary);
  box-shadow: 0 0 0 3px var(--c-primary-soft, rgba(99, 102, 241, 0.18));
}

.field input[aria-invalid="true"] {
  border-color: var(--c-danger);
}

.password-wrap {
  position: relative;
}

.password-wrap input {
  padding-right: 42px;
}

.password-toggle {
  position: absolute;
  top: 50%;
  right: 6px;
  transform: translateY(-50%);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
}

.password-toggle:hover {
  background: var(--bg-card);
  color: var(--text-main);
}

.login-error {
  margin: 0 0 16px;
  padding: 10px 12px;
  border-radius: 8px;
  background: var(--c-danger-soft);
  color: var(--c-danger);
  font-size: 0.8125rem;
  font-weight: 500;
}

.sso-section {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.sso-submit {
  text-decoration: none;
}

.sso-hint {
  margin: 0;
  font-size: 0.75rem;
  color: var(--text-muted);
  text-align: center;
}

.login-divider {
  display: flex;
  align-items: center;
  gap: 12px;
  margin: 20px 0 16px;
  color: var(--text-muted);
  font-size: 0.75rem;
  white-space: nowrap;
}

.login-divider::before,
.login-divider::after {
  content: "";
  height: 1px;
  background: var(--border-subtle);
  flex: 1;
}

.login-submit.secondary {
  background: transparent;
  color: var(--text-main);
  border: 1px solid var(--border-subtle);
}

.login-submit.secondary:hover:not(:disabled) {
  background: var(--bg-app);
  filter: none;
}

.login-submit {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  margin-top: 4px;
  padding: 11px 16px;
  border: none;
  border-radius: 8px;
  background: var(--c-primary);
  color: #fff;
  font-size: 0.9375rem;
  font-weight: 600;
  font-family: var(--font-sans);
  cursor: pointer;
  transition:
    filter 0.15s,
    transform 0.05s;
}

.login-submit:hover:not(:disabled) {
  filter: brightness(1.06);
}

.login-submit:active:not(:disabled) {
  transform: translateY(1px);
}

.login-submit:disabled {
  opacity: 0.7;
  cursor: progress;
}

.spinner {
  width: 15px;
  height: 15px;
  border: 2px solid rgba(255, 255, 255, 0.45);
  border-top-color: #fff;
  border-radius: 50%;
  animation: spin 0.8s linear infinite;
}

@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}

.login-footer {
  margin: 22px 0 0;
  padding-top: 16px;
  border-top: 1px solid var(--border-subtle);
  font-size: 0.75rem;
  line-height: 1.5;
  color: var(--text-muted);
  text-align: center;
}

@media (max-width: 480px) {
  .login-card {
    padding: 24px;
  }
}
</style>
