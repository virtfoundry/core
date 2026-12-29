import { useEffect } from 'react';
import { Provider } from 'react-redux';
import { BrowserRouter, Routes, Route, Navigate } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { Layout } from './components/Layout';
import { Login } from './pages/Login';
import { Dashboard } from './pages/Dashboard';
import { VMs } from './pages/VMs';
import { VMDetail } from './pages/VMDetail';
import { Volumes } from './pages/Volumes';
import { Networks } from './pages/Networks';
import { PublicNetwork } from './pages/PublicNetwork';
import { SecurityGroups } from './pages/SecurityGroups';
import { LoadBalancers } from './pages/LoadBalancers';
import { LoadBalancerCreate } from './pages/LoadBalancerCreate';
import { LoadBalancerDetail } from './pages/LoadBalancerDetail';
import { Snapshots } from './pages/Snapshots';
import { VMSnapshots } from './pages/VMSnapshots';
import { NetworkMap } from './pages/NetworkMap';
import { Nodes } from './pages/Nodes';
import { Tenants } from './pages/Tenants';
import { Offerings } from './pages/Offerings';
import { VPCs } from './pages/VPCs';
import { Templates } from './pages/Templates';
import { SSHKeys } from './pages/SSHKeys';
import { Clusters } from './pages/Clusters';
import { VKSClusterDetail } from './pages/VKSClusterDetail';
import { IAM } from './pages/IAM';
import { VMConsole } from './pages/VMConsole';
import { Settings } from './pages/Settings';

import { I18nProvider } from './lib/i18n';
import { ThemeProvider } from './lib/theme';
import { store } from './store';
import { useAppDispatch, useAppSelector } from './store/hooks';
import { selectAuthStatus, validateSessionThunk } from './store/authSlice';

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 30_000,
      gcTime: 5 * 60_000,
      refetchOnWindowFocus: false,
      refetchOnReconnect: true,
      retry: 1,
    },
  },
});

function ProtectedRoute({ children }: { children: React.ReactNode }) {
  const dispatch = useAppDispatch();
  const status = useAppSelector(selectAuthStatus);

  useEffect(() => {
    if (status === 'idle') {
      void dispatch(validateSessionThunk());
    }
  }, [dispatch, status]);

  if (status === 'idle' || status === 'loading') {
    return (
      <div className="min-h-screen flex items-center justify-center bg-background text-on-surface-variant">
        Loading…
      </div>
    );
  }

  return status === 'authenticated' ? <>{children}</> : <Navigate to="/login" replace />;
}

export default function App() {
  return (
    <Provider store={store}>
      <QueryClientProvider client={queryClient}>
        <ThemeProvider>
          <I18nProvider>
            <BrowserRouter>
              <Routes>
                <Route path="/login" element={<Login />} />
                <Route
                  path="/console"
                  element={
                    <ProtectedRoute>
                      <VMConsole />
                    </ProtectedRoute>
                  }
                />
                <Route
                  path="/"
                  element={
                    <ProtectedRoute>
                      <Layout />
                    </ProtectedRoute>
                  }
                >
                  <Route index element={<Navigate to="/dashboard" replace />} />
                  <Route path="dashboard" element={<Dashboard />} />
                  <Route path="tenants" element={<Tenants />} />
                  <Route path="nodes" element={<Nodes />} />
                  <Route path="offerings" element={<Offerings />} />
                  <Route path="vms" element={<VMs />} />
                  <Route path="vms/:name" element={<VMDetail />} />
                  <Route path="templates" element={<Templates />} />
                  <Route path="ssh-keys" element={<SSHKeys />} />
                  <Route path="clusters" element={<Clusters />} />
                  <Route path="clusters/:name" element={<VKSClusterDetail />} />
                  <Route path="volumes" element={<Volumes />} />
                  <Route path="vpcs" element={<VPCs />} />
                  <Route path="networks/public" element={<PublicNetwork />} />
                  <Route path="networks/map" element={<NetworkMap />} />
                  <Route path="networks" element={<Networks />} />
                  <Route path="security-groups" element={<SecurityGroups />} />
                  <Route path="load-balancers" element={<LoadBalancers />} />
                  <Route path="load-balancers/new" element={<LoadBalancerCreate />} />
                  <Route path="load-balancers/:id" element={<LoadBalancerDetail />} />
                  <Route path="snapshots" element={<Snapshots />} />
                  <Route path="vm-snapshots" element={<VMSnapshots />} />
                  <Route path="iam" element={<IAM />} />
                  <Route path="settings" element={<Settings />} />
                </Route>
              </Routes>
            </BrowserRouter>
          </I18nProvider>
        </ThemeProvider>
      </QueryClientProvider>
    </Provider>
  );
}
