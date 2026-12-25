import { BrowserRouter, Routes, Route, Navigate, useLocation } from 'react-router-dom';
import { AuthProvider } from './context/AuthContext';
import { useAuth } from './context/useAuth';
import Layout from './components/layout/Layout';
import Home from './pages/Home';
import Welcome from './pages/Welcome';
import Dashboard from './pages/Dashboard';
import Assistant from './pages/Assistant';
import AdminExpense from './pages/AdminExpense';
import AdminSharedExpense from './pages/AdminSharedExpense';
import Sessions from './pages/Sessions';
import SessionGames from './pages/SessionGames';
import HeadToHead from './pages/HeadToHead';
import Money from './pages/Money';
import SessionSettlement from './pages/SessionSettlement';
import AdminSettlement from './pages/AdminSettlement';
import AdminTransactionAmend from './pages/AdminTransactionAmend';
import SessionDetail from './pages/SessionDetail';
import Profile from './pages/Profile';
import Admin from './pages/Admin';
import AdminSessions from './pages/AdminSessions';
import AdminMembers from './pages/AdminMembers';
import PendingApproval from './pages/PendingApproval';
import Loading from './components/ui/Loading';
import NotificationHistory from './components/notifications/NotificationHistory';
import NotificationDetail from './components/notifications/NotificationDetail';
import SignInExpiredNotice from './components/auth/SignInExpiredNotice';
import { safeAuthReturn } from './context/auth-redirect';

function ProtectedRoute({ children, requireApproved = true, requireAdmin = false }: {
  children: React.ReactNode;
  requireApproved?: boolean;
  requireAdmin?: boolean;
}) {
  const { isAuthenticated, isLoading, isApproved, isAdmin } = useAuth();
  const location = useLocation();

  if (isLoading) {
    return <Loading />;
  }

  if (!isAuthenticated) {
    return <Navigate to={`/?returnTo=${encodeURIComponent(safeAuthReturn(location.pathname + location.search))}`} replace />;
  }

  if (requireApproved && !isApproved) {
    return <Navigate to="/pending" replace />;
  }

  if (requireAdmin && !isAdmin) {
    return <Navigate to="/dashboard" replace />;
  }

  return <>{children}</>;
}

function AppRoutes() {
  const { isAuthenticated, isLoading, isApproved } = useAuth();

  if (isLoading) {
    return <Loading />;
  }

  return (
    <Routes>
      <Route path="/welcome" element={<Welcome />} />
      <Route path="/" element={isAuthenticated ? <Navigate to={isApproved ? "/dashboard" : "/pending"} replace /> : <Home />} />

      <Route path="/pending" element={
        <ProtectedRoute requireApproved={false}>
          <PendingApproval />
        </ProtectedRoute>
      } />

      <Route element={<Layout />}>
        <Route path="/notifications" element={<ProtectedRoute><NotificationHistory /></ProtectedRoute>} />
        <Route path="/notifications/:id" element={<ProtectedRoute><NotificationDetail /></ProtectedRoute>} />
        <Route path="/games" element={<ProtectedRoute><HeadToHead /></ProtectedRoute>} />
        <Route path="/sessions/:id/games" element={<ProtectedRoute><SessionGames /></ProtectedRoute>} />
        <Route path="/assistant" element={<ProtectedRoute><Assistant /></ProtectedRoute>} />
        <Route path="/admin/sessions/:id/expense" element={<ProtectedRoute requireAdmin><AdminExpense /></ProtectedRoute>} />
        <Route path="/admin/expenses/new" element={<ProtectedRoute requireAdmin><AdminSharedExpense /></ProtectedRoute>} />
        <Route path="/admin/transactions/:id/amend" element={<ProtectedRoute requireAdmin><AdminTransactionAmend /></ProtectedRoute>} />
        <Route path="/dashboard" element={
          <ProtectedRoute>
            <Dashboard />
          </ProtectedRoute>
        } />

        <Route path="/sessions" element={
          <ProtectedRoute>
            <Sessions />
          </ProtectedRoute>
        } />

        <Route path="/sessions/:id" element={
          <ProtectedRoute>
            <SessionDetail />
          </ProtectedRoute>
        } />

        <Route path="/sessions/:id/settlement" element={
          <ProtectedRoute>
            <SessionSettlement />
          </ProtectedRoute>
        } />

        <Route path="/admin/sessions/:id/settle" element={
          <ProtectedRoute requireAdmin>
            <AdminSettlement />
          </ProtectedRoute>
        } />

        <Route path="/money" element={
          <ProtectedRoute>
            <Money />
          </ProtectedRoute>
        } />

        <Route path="/profile" element={
          <ProtectedRoute requireApproved={false}>
            <Profile />
          </ProtectedRoute>
        } />

        <Route path="/admin" element={
          <ProtectedRoute requireAdmin>
            <Admin />
          </ProtectedRoute>
        } />

        <Route path="/admin/sessions" element={
          <ProtectedRoute requireAdmin>
            <AdminSessions />
          </ProtectedRoute>
        } />

        <Route path="/admin/members" element={
          <ProtectedRoute requireAdmin>
            <AdminMembers />
          </ProtectedRoute>
        } />
      </Route>
    </Routes>
  );
}

export default function App() {
  return (
    <BrowserRouter>
      <AuthProvider>
        <SignInExpiredNotice />
        <AppRoutes />
      </AuthProvider>
    </BrowserRouter>
  );
}
