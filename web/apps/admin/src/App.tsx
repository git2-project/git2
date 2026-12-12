import { AppShell, RequireAuth, SignInPage } from "@git2/ui";
import { Navigate, Route, Routes } from "react-router-dom";
import "./admin.css";
import { AdminLayout } from "./AdminLayout";
import { SetupGate } from "./components/SetupGate";
import { adminIntro } from "./intro";
import { NewUserPage } from "./pages/NewUserPage";
import { SetupPage } from "./pages/SetupPage";
import { UserPage } from "./pages/UserPage";
import { UsersPage } from "./pages/UsersPage";

const dashPlane = { label: "Dash", href: "/" };

// Admin has no self-registration: accounts are made on the Users page
// (WBS-3.1). The first admin comes from the setup wizard at /admin/setup
// (WBS-11.1, FR-64); on a fresh install the sign-in page sends people there.
export function App() {
  return (
    <Routes>
      <Route
        path="/sign-in"
        element={
          <SetupGate>
            <SignInPage plane="Admin" intro={adminIntro} otherPlane={dashPlane} />
          </SetupGate>
        }
      />
      <Route path="/setup" element={<SetupPage />} />
      <Route element={<RequireAuth />}>
        <Route element={<AppShell plane="Admin" otherPlane={dashPlane} />}>
          <Route element={<AdminLayout />}>
            <Route index element={<Navigate to="/users" replace />} />
            <Route path="users" element={<UsersPage />} />
            <Route path="users/new" element={<NewUserPage />} />
            <Route path="users/:id" element={<UserPage />} />
          </Route>
        </Route>
      </Route>
      <Route path="*" element={<Navigate to="/" replace />} />
    </Routes>
  );
}
