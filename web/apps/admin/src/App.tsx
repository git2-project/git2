import { AppShell, RequireAuth, SignInPage } from "@git2/ui";
import { Navigate, Route, Routes } from "react-router-dom";
import "./admin.css";
import { AdminLayout } from "./AdminLayout";
import { adminIntro } from "./intro";
import { AuthenticationPage } from "./pages/auth/AuthenticationPage";
import { LdapPage } from "./pages/auth/LdapPage";
import { NewOidcProviderPage } from "./pages/auth/NewOidcProviderPage";
import { OidcProviderPage } from "./pages/auth/OidcProviderPage";
import { NewTeamPage } from "./pages/NewTeamPage";
import { NewUserPage } from "./pages/NewUserPage";
import { TeamPage } from "./pages/TeamPage";
import { TeamsPage } from "./pages/TeamsPage";
import { UserPage } from "./pages/UserPage";
import { UsersPage } from "./pages/UsersPage";

const dashPlane = { label: "Dash", href: "/" };

// Admin has no self-registration: accounts are made on the Users page
// (WBS-3.1). The first admin comes from the setup wizard (WBS-11.1).
export function App() {
  return (
    <Routes>
      <Route path="/sign-in" element={<SignInPage plane="Admin" intro={adminIntro} otherPlane={dashPlane} />} />
      <Route element={<RequireAuth />}>
        <Route element={<AppShell plane="Admin" otherPlane={dashPlane} />}>
          <Route element={<AdminLayout />}>
            <Route index element={<Navigate to="/users" replace />} />
            <Route path="users" element={<UsersPage />} />
            <Route path="users/new" element={<NewUserPage />} />
            <Route path="users/:id" element={<UserPage />} />
            <Route path="authentication" element={<AuthenticationPage />} />
            <Route path="authentication/oidc/new" element={<NewOidcProviderPage />} />
            <Route path="authentication/oidc/:id" element={<OidcProviderPage />} />
            <Route path="authentication/ldap" element={<LdapPage />} />
            <Route path="teams" element={<TeamsPage />} />
            <Route path="teams/new" element={<NewTeamPage />} />
            <Route path="teams/:id" element={<TeamPage />} />
          </Route>
        </Route>
      </Route>
      <Route path="*" element={<Navigate to="/" replace />} />
    </Routes>
  );
}
