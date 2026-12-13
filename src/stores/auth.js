import { defineStore } from "pinia";
import { computed, ref } from "vue";
import {
  getSession,
  login as apiLogin,
  logout as apiLogout,
} from "@/lib/api.js";

/**
 * Dashboard authentication: the login page gate and the signed-in user.
 *
 * The server decides whether authentication is configured at all. When it
 * is not, `authenticated` is true from the start and the app skips the
 * login page, matching an install that never set a password.
 */
export const useAuthStore = defineStore("auth", () => {
  const user = ref(null);
  const authRequired = ref(false);
  const ready = ref(false);
  const signingIn = ref(false);

  const authenticated = computed(
    () => !authRequired.value || user.value !== null,
  );

  /** Ask the server for the current session state. */
  async function init() {
    try {
      const state = await getSession();
      authRequired.value = Boolean(state.auth_required);
      user.value = state.authenticated ? state.username || "" : null;
    } catch (error) {
      // A network failure should not lock the user out of the shell; the
      // API calls will surface the real problem.
      console.error("Failed to check the session:", error);
      authRequired.value = false;
      user.value = null;
    } finally {
      ready.value = true;
    }
  }

  /** Sign in; throws with a readable message on failure. */
  async function signIn(username, password) {
    signingIn.value = true;
    try {
      const state = await apiLogin(username, password);
      authRequired.value = Boolean(state.auth_required);
      user.value = state.username || username;
      return true;
    } finally {
      signingIn.value = false;
    }
  }

  /** Sign out and forget the local user. */
  async function signOut() {
    try {
      await apiLogout();
    } catch (error) {
      console.error("Failed to sign out:", error);
    }
    user.value = null;
  }

  /** Called when an API response says the session is gone. */
  function expire() {
    if (authRequired.value) {
      user.value = null;
    }
  }

  return {
    user,
    authRequired,
    ready,
    signingIn,
    authenticated,
    init,
    signIn,
    signOut,
    expire,
  };
});
