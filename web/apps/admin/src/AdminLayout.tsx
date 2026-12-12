import { useAuth } from "@git2/ui";
import { NavLink, Outlet } from "react-router-dom";

// Sections of Admin. Teams and Authentication (OIDC, LDAP) join as their
// pages land; the API for them already exists.
const sections = [
  { to: "/users", label: "Users" },
  { to: "/audit-log", label: "Audit log" },
  { to: "/settings", label: "Settings" },
];

// AdminLayout puts the section menu next to the page. Admin is for the admin
// instance role only: everyone else gets an explanation instead of pages
// whose every call would answer 403. The server checks the role on each
// call anyway, so this is about clarity, not protection.
export function AdminLayout() {
  const { user } = useAuth();

  if (user && user.role !== "admin") {
    return (
      <section className="admin-page admin-narrow">
        <h1>Admin is for administrators</h1>
        <p>
          You are signed in as <strong>{user.username}</strong>, which has the <strong>user</strong> role. Ask an
          administrator of this git2 instance if you need access.
        </p>
        <p>
          <a href="/">Go to Dash</a>
        </p>
      </section>
    );
  }

  return (
    <div className="admin-layout">
      <nav className="admin-nav" aria-label="Administration">
        {sections.map((s) => (
          <NavLink key={s.to} to={s.to}>
            {s.label}
          </NavLink>
        ))}
      </nav>
      <div className="admin-main">
        <Outlet />
      </div>
    </div>
  );
}
