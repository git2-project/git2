import { NavLink, Outlet } from "react-router-dom";

// SettingsLayout is /settings: the signed-in user's own settings, reached
// from the username in the top bar. "settings" is a reserved username
// (auth-svc/user.go), so the path never meets a user's page.
export function SettingsLayout() {
  return (
    <section className="dash-page">
      <header className="dash-page-header">
        <h1>Settings</h1>
      </header>
      <nav className="dash-tabs" aria-label="Settings">
        <NavLink to="tokens">Access tokens</NavLink>
        <NavLink to="keys">SSH keys</NavLink>
      </nav>
      <Outlet />
    </section>
  );
}
